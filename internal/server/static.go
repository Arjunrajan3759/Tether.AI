package server

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
)

// Static receives either embedded dist assets or a developer file root.
func Static(assets fs.FS) http.Handler { return http.FileServer(http.FS(assets)) }

// DevelopmentStatic proxies the live Vite server, including its HMR connection.
func DevelopmentStatic() http.Handler {
	proxy, _ := DevelopmentStaticAt("http://127.0.0.1:5173")
	return proxy
}

// DevelopmentStaticAt allows a separate Vite origin without changing API/data behavior.
func DevelopmentStaticAt(frontend string) (http.Handler, error) {
	target, err := url.Parse(frontend)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" || target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return nil, fmt.Errorf("dev_frontend must be an absolute HTTP(S) URL without credentials, query or fragment")
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		writeError(w, 502, "frontend_unavailable", "start npm --prefix web run dev")
	}
	return proxy, nil
}
