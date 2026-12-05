package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tether-ai/tether/internal/attachment"
	"github.com/tether-ai/tether/internal/config"
	"github.com/tether-ai/tether/internal/conversation"
)

func attachmentFixture(t *testing.T) (*httptest.Server, *conversation.SQLiteStore, config.Paths, string) {
	t.Helper()
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversation.Open(context.Background(), paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s, err := attachment.New(context.Background(), paths.DataDir, store, 1024)
	if err != nil {
		t.Fatal(err)
	}
	chat, err := store.Create(context.Background(), "fixture/model", "")
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(New(Options{Store: store, Attachments: s, MaxAttachmentBytes: 1024}))
	t.Cleanup(api.Close)
	return api, store, paths, chat.ID
}

func multipartUpload(t *testing.T, url, filename, media, content string, extra bool, chunked bool) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="file"; filename="`+filename+`"`)
	header.Set("Content-Type", media)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(part, content); err != nil {
		t.Fatal(err)
	}
	if extra {
		if err = writer.WriteField("extra", "reject me"); err != nil {
			t.Fatal(err)
		}
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, url, &body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if chunked {
		request.ContentLength = -1
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, data
}

func requestAPI(t *testing.T, method, url string) (int, []byte) {
	t.Helper()
	request, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, data
}

func TestM1AttachmentHTTPAPI(t *testing.T) {
	api, store, paths, id := attachmentFixture(t)
	url := api.URL + "/api/conversations/" + id + "/attachments"
	status, data := requestAPI(t, "GET", url)
	if status != 200 || !strings.Contains(string(data), `"attachments":[]`) {
		t.Fatalf("empty list=%d %s", status, data)
	}
	status, data = multipartUpload(t, url, "notes.txt", "text/plain", "hello attachment", false, false)
	if status != 201 {
		t.Fatalf("upload=%d %s", status, data)
	}
	var a attachment.Attachment
	if err := json.Unmarshal(data, &a); err != nil || a.ID == "" || a.Status != "processing" {
		t.Fatalf("upload metadata=%s %v", data, err)
	}
	if bytes.Contains(data, []byte("relative_path")) || bytes.Contains(data, []byte(paths.DataDir)) {
		t.Fatalf("internal filesystem path leaked: %s", data)
	}
	stored, err := store.GetAttachment(context.Background(), a.ID)
	if err != nil || filepath.IsAbs(stored.RelativePath) {
		t.Fatalf("stored metadata=%+v %v", stored, err)
	}
	file := filepath.Join(paths.DataDir, filepath.FromSlash(stored.RelativePath))
	status, data = requestAPI(t, "GET", api.URL+"/api/attachments/"+a.ID)
	if status != 200 || !bytes.Contains(data, []byte(a.ID)) {
		t.Fatalf("get=%d %s", status, data)
	}
	status, data = requestAPI(t, "GET", url)
	if status != 200 || !bytes.Contains(data, []byte(a.ID)) {
		t.Fatalf("list=%d %s", status, data)
	}
	status, data = requestAPI(t, "DELETE", api.URL+"/api/attachments/"+a.ID)
	if status != 200 {
		t.Fatalf("delete=%d %s", status, data)
	}
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("file survived delete: %v", err)
	}
	if _, err = store.GetAttachment(context.Background(), a.ID); !errors.Is(err, attachment.ErrNotFound) {
		t.Fatalf("metadata survived delete: %v", err)
	}
	status, data = requestAPI(t, "GET", api.URL+"/api/attachments/"+a.ID)
	if status != 404 || !bytes.Contains(data, []byte("attachment_not_found")) {
		t.Fatalf("missing=%d %s", status, data)
	}
}

func TestM1AttachmentHTTPRejections(t *testing.T) {
	api, store, paths, id := attachmentFixture(t)
	url := api.URL + "/api/conversations/" + id + "/attachments"
	for _, tc := range []struct {
		name, filename, media, body, code string
		status                            int
		extra, chunked                    bool
	}{
		{"disallowed", "run.exe", "application/octet-stream", "program", "unsupported_media_type", 415, false, false},
		{"spoofed", "picture.png", "image/png", "text", "unsupported_media_type", 415, false, false},
		{"oversize", "large.txt", "text/plain", strings.Repeat("a", 4096), "file_too_large", 413, false, false},
		{"chunked oversize", "large.txt", "text/plain", strings.Repeat("a", 4096), "file_too_large", 413, false, true},
		{"extra fields", "notes.txt", "text/plain", "hello", "invalid_request", 400, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, data := multipartUpload(t, url, tc.filename, tc.media, tc.body, tc.extra, tc.chunked)
			if status != tc.status || !bytes.Contains(data, []byte(tc.code)) {
				t.Fatalf("rejection=%d %s", status, data)
			}
			list, err := store.ListAttachments(context.Background(), id)
			if err != nil || len(list) != 0 {
				t.Fatalf("rejected upload stored rows: %v %v", list, err)
			}
			err = filepath.WalkDir(filepath.Join(paths.DataDir, "attachments"), func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !entry.IsDir() {
					t.Errorf("rejected upload wrote file %s", path)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
	status, data := requestAPI(t, "GET", api.URL+"/api/conversations/missing/attachments")
	if status != 404 || !bytes.Contains(data, []byte("conversation_not_found")) {
		t.Fatalf("missing conversation=%d %s", status, data)
	}
}

func TestAttachmentLoopbackRestriction(t *testing.T) {
	for _, tc := range []struct {
		remote, local string
		allowed       bool
	}{
		{"127.0.0.1:1234", "127.0.0.1:8080", true},
		{"192.0.2.1:1234", "127.0.0.1:8080", false},
		{"127.0.0.1:1234", "192.0.2.1:8080", false},
		{"[::1]:1234", "[::1]:8080", false},
	} {
		request := httptest.NewRequest("GET", "http://localhost/api/attachments/missing", nil)
		request.RemoteAddr = tc.remote
		local, err := net.ResolveTCPAddr("tcp", tc.local)
		if err != nil {
			t.Fatal(err)
		}
		request = request.WithContext(context.WithValue(request.Context(), http.LocalAddrContextKey, local))
		if got := attachmentLoopback(request); got != tc.allowed {
			t.Fatalf("remote=%s local=%s allowed=%v", tc.remote, tc.local, got)
		}
		if !tc.allowed {
			response := httptest.NewRecorder()
			New(Options{}).ServeHTTP(response, request)
			if response.Code != 403 || !strings.Contains(response.Body.String(), "attachments_loopback_only") {
				t.Fatalf("exposed attachments: %d %s", response.Code, response.Body.String())
			}
		}
	}
}

func TestDeleteAndClearHTTPIncludeAttachmentFiles(t *testing.T) {
	api, store, paths, id := attachmentFixture(t)
	other, err := store.Create(context.Background(), "fixture/other", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, chatID := range []string{id, other.ID} {
		status, data := multipartUpload(t, api.URL+"/api/conversations/"+chatID+"/attachments", "notes.txt", "text/plain", "keep", false, false)
		if status != 201 {
			t.Fatalf("upload=%d %s", status, data)
		}
	}
	status, data := requestAPI(t, "DELETE", api.URL+"/api/conversations/"+id)
	if status != 200 {
		t.Fatalf("delete chat=%d %s", status, data)
	}
	list, err := store.ListAttachments(context.Background(), other.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("unrelated chat lost attachments: %v %v", list, err)
	}
	if _, err = os.Stat(filepath.Join(paths.DataDir, filepath.FromSlash(list[0].RelativePath))); err != nil {
		t.Fatal(err)
	}
	status, data = requestAPI(t, "DELETE", api.URL+"/api/conversations")
	if status != 200 {
		t.Fatalf("clear=%d %s", status, data)
	}
	list, err = store.ListAttachments(context.Background(), "")
	if err != nil || len(list) != 0 {
		t.Fatalf("clear left metadata: %v %v", list, err)
	}
	err = filepath.WalkDir(filepath.Join(paths.DataDir, "attachments"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			t.Errorf("clear left file %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
