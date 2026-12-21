package webdav

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mnemo-go/internal/model"
)

func TestParsePropfindComplexResourcetypeAndRejectsHTML(t *testing.T) {
	xmlDoc := `<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">
  <d:response>
    <d:href>/dav/</d:href>
    <d:propstat>
      <d:prop>
        <d:resourcetype><d:collection/><oc:share-types>user</oc:share-types></d:resourcetype>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`
	entries, err := parsePropfind([]byte(xmlDoc))
	if err != nil || len(entries) != 1 || !entries[0].davBool("resourcetype", "collection") {
		t.Fatalf("complex resourcetype should be recognized as collection: entries=%+v err=%v", entries, err)
	}

	htmlDoc := `<!DOCTYPE html><html><body><h1>Login</h1></body></html>`
	if _, err := parsePropfind([]byte(htmlDoc)); err == nil {
		t.Fatal("HTML login page should be rejected instead of parsed as empty WebDAV list")
	}
}

func TestCheckCollectionFollowsSameOriginTrailingSlashRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dav" {
			w.Header().Set("Location", "/dav/")
			w.WriteHeader(http.StatusMovedPermanently)
			return
		}
		if r.Method != "PROPFIND" {
			t.Errorf("redirect downgraded method to %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if user, pass, ok := r.BasicAuth(); !ok || user != "alice" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>/dav/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`)
	}))
	defer server.Close()

	client, err := New(&model.ConnConfig{
		Endpoint: server.URL + "/dav",
		Username: "alice",
		Password: "secret",
	}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckCollection(t.Context()); err != nil {
		t.Fatalf("CheckCollection failed across same-origin redirect: %v", err)
	}
}

func TestListRejectsHTMLResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "<html><body>Sign in</body></html>")
	}))
	defer server.Close()

	client, err := New(&model.ConnConfig{Endpoint: server.URL + "/dav/"}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.List(t.Context(), "/")
	if err == nil || !strings.Contains(err.Error(), "网页") {
		t.Fatalf("expected descriptive HTML rejection error, got: %v", err)
	}
}
