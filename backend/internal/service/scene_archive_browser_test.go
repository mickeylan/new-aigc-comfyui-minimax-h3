package service

import (
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// Opt-in browser acceptance server: ONLY newTestDB + t.TempDir, never workspace/user data.
// PREVIS_ARCHIVE_BROWSER=1 go test ./internal/service -run TestSceneArchiveBrowserServer -count=1 -v
func TestSceneArchiveBrowserServer(t *testing.T) {
	if os.Getenv("PREVIS_ARCHIVE_BROWSER") != "1" {
		t.Skip("isolated browser acceptance only")
	}
	router, _, _ := newSceneArchiveRouter(t)
	listener, err := net.Listen("tcp", "127.0.0.1:18079")
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{}, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "http://127.0.0.1:5179")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/__isolated_stop" && r.Method == http.MethodPost {
			w.WriteHeader(204)
			select {
			case stopped <- struct{}{}:
			default:
			}
			return
		}
		router.ServeHTTP(w, r)
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	defer server.Close()
	go server.Serve(listener)
	t.Log("ISOLATED_ARCHIVE_SERVER_READY=127.0.0.1:18079; memory DB and temporary storage only")
	select {
	case <-stopped:
		t.Log("ISOLATED_ARCHIVE_SERVER_STOPPED=PASS")
	case <-time.After(10 * time.Minute):
		t.Fatal("browser acceptance timed out")
	}
}
