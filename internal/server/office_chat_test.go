package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
	"github.com/tether-ai/tether/internal/attachment/extractors"
	"github.com/tether-ai/tether/internal/config"
	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/discovery"
	"github.com/tether-ai/tether/internal/runtime"
)

func TestM4OfficeAPIErrorRecoveryAndInference(t *testing.T) {
	ctx := context.Background()
	payloads := make(chan []runtime.Message, 6)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"echo"}]}`)
			return
		}
		var body struct {
			Messages []runtime.Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		payloads <- body.Messages
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversation.Open(ctx, paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	s, err := attachment.New(ctx, paths.DataDir, store, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.EnableExtraction(ctx, attachment.ExtractOptions{MaxPages: 2, MaxTextBytes: 1024}, extractors.Office{}); err != nil {
		t.Fatal(err)
	}
	registry := discovery.NewRegistry()
	if err = registry.Register(&discovery.GenericProvider{ProviderName: "fixture", BaseURL: provider.URL}); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(New(Options{Store: store, Resolver: registry, Runtime: &runtime.OpenAIClient{}, Attachments: s, MaxAttachmentBytes: 1 << 20, MaxAttachmentPromptBytes: 1024, Timeout: time.Second}))
	defer api.Close()
	for _, tc := range []struct {
		ext, mime, main, xml string
		extra                map[string]string
	}{
		{"docx", "wordprocessingml.document", "word/document.xml", `<document><p><t>M4_ORCHID</t></p></document>`, nil},
		{"pptx", "presentationml.presentation", "ppt/presentation.xml", `<presentation xmlns:r="r"><sldIdLst><sldId r:id="slide"/></sldIdLst></presentation>`, map[string]string{"ppt/_rels/presentation.xml.rels": `<Relationships><Relationship Id="slide" Target="slides/slide1.xml"/></Relationships>`, "ppt/slides/slide1.xml": `<sld><p><t>M4_ORCHID</t></p></sld>`}},
		{"xlsx", "spreadsheetml.sheet", "xl/workbook.xml", `<workbook xmlns:r="r"><sheets><sheet name="Budget" r:id="sheet"/></sheets></workbook>`, map[string]string{"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="sheet" Target="worksheets/sheet1.xml"/></Relationships>`, "xl/worksheets/sheet1.xml": `<worksheet><row><c r="A1" t="inlineStr"><is><t>M4_ORCHID</t></is></c></row></worksheet>`}},
	} {
		t.Run(tc.ext, func(t *testing.T) {
			chat := createChat(t, api.URL, "fixture/echo")
			upload := func(broken bool) attachment.Attachment {
				var b bytes.Buffer
				z := zip.NewWriter(&b)
				files := map[string]string{"[Content_Types].xml": `<Types><Override PartName="/` + tc.main + `" ContentType="application/vnd.openxmlformats-officedocument.` + tc.mime + `.main+xml"/></Types>`, "_rels/.rels": `<Relationships><Relationship Id="main" Target="` + tc.main + `"/></Relationships>`, tc.main: tc.xml}
				for k, v := range tc.extra {
					files[k] = v
				}
				if broken {
					files[tc.main] = "<broken>"
				}
				for k, v := range files {
					w, e := z.Create(k)
					if e != nil {
						t.Fatal(e)
					}
					if _, e = io.WriteString(w, v); e != nil {
						t.Fatal(e)
					}
				}
				if e := z.Close(); e != nil {
					t.Fatal(e)
				}
				code, data := multipartUpload(t, api.URL+"/api/conversations/"+chat.ID+"/attachments", "notes."+tc.ext, "application/vnd.openxmlformats-officedocument."+tc.mime, b.String(), false, false)
				if code != 201 {
					t.Fatalf("upload: %d %s", code, data)
				}
				var a attachment.Attachment
				if e := json.Unmarshal(data, &a); e != nil {
					t.Fatal(e)
				}
				deadline := time.Now().Add(3 * time.Second)
				for time.Now().Before(deadline) {
					response, e := http.Get(api.URL + "/api/attachments/" + a.ID)
					if e != nil {
						t.Fatal(e)
					}
					e = json.NewDecoder(response.Body).Decode(&a)
					response.Body.Close()
					if e != nil {
						t.Fatal(e)
					}
					if a.Status == "ready" || a.Status == "error" {
						return a
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("never completed: %+v", a)
				return a
			}
			bad := upload(true)
			if bad.Status != "error" || bad.Error == "" || len(bad.Extracted) != 0 {
				t.Fatalf("malformed Office did not fail visibly: %+v", bad)
			}
			good := upload(false)
			if good.Status != "ready" {
				t.Fatalf("worker did not recover: %+v", good)
			}
			persisted, e := store.GetAttachment(ctx, good.ID)
			if e != nil || len(persisted.Extracted) == 0 {
				t.Fatalf("missing persisted text: %+v %v", persisted, e)
			}
			for turn := 0; turn < 2; turn++ {
				response := streamChat(t, api.URL, chat.ID)
				reply, _ := io.ReadAll(response.Body)
				response.Body.Close()
				if !bytes.Contains(reply, []byte("event: done")) {
					t.Fatalf("server did not survive: %s", reply)
				}
				select {
				case messages := <-payloads:
					blocks := 0
					for _, m := range messages {
						if strings.Contains(m.Content, "M4_ORCHID") {
							blocks++
							if m.Role != "user" || !strings.Contains(m.Content, "[Attachment: notes."+tc.ext) || !strings.Contains(m.Content, "page 1") || len(m.Content) > 1024 {
								t.Fatalf("bad Office provenance/budget: %+v", m)
							}
						}
						if len(m.ContentParts) > 0 {
							t.Fatal("Office sent as image/binary")
						}
					}
					if blocks != 1 || messages[len(messages)-1].Content != "hello" {
						t.Fatalf("bad assembly: %+v", messages)
					}
				case <-time.After(time.Second):
					t.Fatal("missing upstream request")
				}
			}
			_, history, e := store.Get(ctx, chat.ID)
			if e != nil {
				t.Fatal(e)
			}
			for _, m := range history {
				if strings.Contains(m.Content, "M4_ORCHID") {
					t.Fatal("Office text leaked into stored messages")
				}
			}
			if err := s.Remove(ctx, good.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
