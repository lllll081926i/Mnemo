package s3

import (
	"bytes"
	"io"
	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"net/http"
	"strings"
	"testing"
)

func TestS3ScopedVersions(t *testing.T) {
	old := TransportOverride
	t.Cleanup(func() { TransportOverride = old })
	TransportOverride = uploadRoundTripper(func(req *http.Request) (*http.Response, error) {
		h := make(http.Header)
		query := req.URL.Query()
		body := "abc"
		if query.Has("versions") {
			if query.Get("prefix") != "mount/root/a" {
				t.Fatal(query)
			}
			body = `<ListVersionsResult><IsTruncated>false</IsTruncated><DeleteMarker><Key>mount/root/a</Key><VersionId>gone</VersionId><LastModified>2025-05-02T00:00:00Z</LastModified></DeleteMarker><Version><Key>mount/root/a</Key><VersionId>v1</VersionId><Size>3</Size><LastModified>2025-05-01T00:00:00Z</LastModified></Version><Version><Key>mount/root/abc</Key><VersionId>v2</VersionId></Version></ListVersionsResult>`
		} else {
			if query.Get("versionId") != "v1" || req.URL.Path != "/bucket/mount/root/a" {
				t.Fatal(query, req.URL.Path)
			}
			h.Set("X-Amz-Version-Id", "v1")
		}
		return &http.Response{Request: req, StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	c := drive.Context{Token: &model.TokenInfo{Conn: testS3Config()}}
	d := &Driver{}
	versions, err := d.ListVersions(t.Context(), c, "/a")
	if err != nil || len(versions) != 2 || !versions[0].Deleted || versions[1].ID != "v1" {
		t.Fatal(versions, err)
	}
	var dst bytes.Buffer
	if err := d.WriteVersion(t.Context(), c, "/a", "v1", &dst); err != nil || dst.String() != "abc" {
		t.Fatal(err)
	}
}
