package vfs

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSigV4S3PublishedExample(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	signS3(req, "us-east-1", "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "", time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	const want = "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("authorization = %s", got)
	}
	if got := awsQuery(url.Values{"a-": {"?"}, "a": {"z", " ", "+"}}); got != "a=%20&a=%2B&a=z&a-=%3F" {
		t.Fatal(got)
	}
}

// Validate signed headers and recompute signatures from the actual HTTP wire
// values. Test query names have no prefix dependencies and no repeated values.
func checkS3WireSignature(t *testing.T, r *http.Request, region string) {
	t.Helper()
	auth := r.Header.Get("Authorization")
	fields := strings.Split(auth, ", ")
	if len(fields) != 3 {
		t.Errorf("invalid SigV4 authorization %q", auth)
		return
	}
	stamp := r.Header.Get("X-Amz-Date")
	if len(stamp) != 16 {
		t.Errorf("date = %q", stamp)
		return
	}
	scope := stamp[:8] + "/" + region + "/s3/aws4_request"
	if fields[0] != "AWS4-HMAC-SHA256 Credential=test-access/"+scope {
		t.Errorf("scope %q", fields[0])
	}
	signed := strings.TrimPrefix(fields[1], "SignedHeaders=")
	if r.Header.Get("Range") != "" && !strings.Contains(signed, ";range;") {
		t.Error("Range is unsigned")
	}
	var headers strings.Builder
	for _, key := range strings.Split(signed, ";") {
		value := r.Header.Get(key)
		if key == "host" {
			value = r.Host
		}
		headers.WriteString(key + ":" + value + "\n")
	}
	query := strings.ReplaceAll(r.URL.Query().Encode(), "+", "%20")
	if r.URL.RawQuery != query {
		t.Errorf("query %q should be %q", r.URL.RawQuery, query)
	}
	const emptyDigest = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	req := strings.Join([]string{r.Method, r.URL.EscapedPath(), query, headers.String(), signed, emptyDigest}, "\n")
	digest := sha256.Sum256([]byte(req))
	toSign := fmt.Sprintf("AWS4-HMAC-SHA256\n%s\n%s\n%x", stamp, scope, digest)
	key := []byte("AWS4test-secret")
	for _, part := range []string{stamp[:8], region, "s3", "aws4_request", toSign} {
		h := hmac.New(sha256.New, key)
		io.WriteString(h, part)
		key = h.Sum(nil)
	}
	if fields[2] != "Signature="+hex.EncodeToString(key) {
		t.Errorf("wire signature did not verify for %s %s", r.Method, r.URL)
	}
}

func TestR2ListPaginationRangeAndSidecars(t *testing.T) {
	const token = "a+b/键=& space"
	const movie = "电影 + #.mkv"
	data := "0123456789"
	var rootCalls atomic.Int32
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkS3WireSignature(t, r, "auto")
		if r.Header.Get("X-Amz-Security-Token") != "temporary" {
			t.Error("missing session token")
		}
		if r.URL.Query().Get("list-type") == "2" {
			if r.URL.Path != "/bucket" || r.URL.Query().Get("delimiter") != "/" {
				t.Errorf("list %v", r.URL)
				w.WriteHeader(400)
				return
			}
			switch r.URL.Query().Get("prefix") {
			case "media/":
				rootCalls.Add(1)
				switch r.URL.Query().Get("continuation-token") {
				case "":
					fmt.Fprint(w, `<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>a+b/键=&amp; space</NextContinuationToken><CommonPrefixes><Prefix>media/S01/</Prefix></CommonPrefixes><Contents><Key>media/</Key><Size>0</Size></Contents><Contents><Key>media/one.mkv</Key><ETag>&quot;one&quot;</ETag><Size>10</Size></Contents></ListBucketResult>`)
				case token:
					fmt.Fprint(w, `<ListBucketResult><CommonPrefixes><Prefix>media/S02/</Prefix></CommonPrefixes><Contents><Key>media/two.mkv</Key><Size>20</Size></Contents></ListBucketResult>`)
				default:
					t.Errorf("incorrect continuation %v", r.URL)
				}
			case "media/S01/":
				fmt.Fprintf(w, `<ListBucketResult><Contents><Key>media/S01/%s</Key><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>&quot;abc-3&quot;</ETag><Size>10</Size></Contents><Contents><Key>media/S01/电影 + #.en.forced.ass</Key><Size>3</Size></Contents><Contents><Key>media/S01/different.srt</Key><Size>3</Size></Contents></ListBucketResult>`, movie)
			default:
				t.Errorf("unexpected prefix %q", r.URL.RawQuery)
			}
			return
		}
		if r.URL.Path != "/bucket/media/S01/"+movie {
			http.NotFound(w, r)
			return
		}
		if !strings.Contains(r.URL.EscapedPath(), "%20%2B%20%23") {
			t.Errorf("raw path %q", r.URL.EscapedPath())
		}
		w.Header().Set("ETag", `"abc-3"`)
		http.ServeContent(w, r, movie, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), strings.NewReader(data))
	}))
	defer fixture.Close()
	origin, _ := url.Parse(fixture.URL)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, origin.Host)
	}
	s3, err := NewS3(S3Config{ID: "r2", Endpoint: "http://account.r2.cloudflarestorage.com:" + origin.Port(), Bucket: "bucket", Prefix: "media/", AccessKeyID: "test-access", SecretAccessKey: "test-secret", SessionToken: "temporary", Client: &http.Client{Transport: transport}})
	if err != nil {
		t.Fatal(err)
	}
	defer s3.Close()
	rows, err := s3.List(t.Context(), "/")
	var names []string
	for _, row := range rows {
		names = append(names, row.Path)
	}
	if err != nil || !reflect.DeepEqual(names, []string{"S01", "one.mkv", "S02", "two.mkv"}) {
		t.Fatalf("list = %v, %v", rows, err)
	}
	if row, err := s3.Stat(t.Context(), "S02"); err != nil || !row.IsDir {
		t.Fatalf("virtual dir = %+v, %v", row, err)
	}
	rows[0].Name = "mutated"
	rows, err = s3.List(t.Context(), "")
	if err != nil || rows[0].Name != "S01" || rootCalls.Load() != 2 {
		t.Fatalf("cached list = %v, %v, requests %d", rows, err, rootCalls.Load())
	}
	rows, err = s3.List(t.Context(), "S01")
	if err != nil || len(rows) != 3 || rows[0].ETag != `"abc-3"` || rows[0].ModTime.IsZero() {
		t.Fatalf("folder = %v, %v", rows, err)
	}
	subtitles, err := FindSidecars(t.Context(), s3, "S01/"+movie)
	if err != nil || len(subtitles) != 1 || subtitles[0].Language != "en" || !subtitles[0].Forced {
		t.Fatalf("subtitles %v %v", subtitles, err)
	}
	info, err := s3.Stat(t.Context(), "S01/"+movie)
	if err != nil || info.Size != 10 || info.ETag != `"abc-3"` {
		t.Fatalf("stat = %+v, %v", info, err)
	}
	reader, size, err := s3.OpenRange(WithExpectedETag(t.Context(), info.ETag), "S01/"+movie, 2, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	bytes, err := io.ReadAll(reader)
	if err != nil || size != 10 || string(bytes) != "23456" {
		t.Fatalf("read %q %d %v", bytes, size, err)
	}
	if _, err := reader.Seek(4, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	bytes, err = io.ReadAll(reader)
	if err != nil || string(bytes) != "456" {
		t.Fatalf("seek read %q %v", bytes, err)
	}
}

func TestS3PublicDomainIsUnsigned(t *testing.T) {
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkS3WireSignature(t, r, "us-west-2")
		fmt.Fprint(w, `<ListBucketResult><Contents><Key>prefix/sample.mp4</Key><Size>4</Size></Contents></ListBucketResult>`)
	}))
	defer bucket.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/public/prefix/sample.mp4" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Amz-Date") != "" {
			t.Errorf("unexpected public request %v", r)
		}
		http.ServeContent(w, r, "sample.mp4", time.Time{}, strings.NewReader("abcd"))
	}))
	defer public.Close()
	s, err := NewS3(S3Config{ID: "s3", Region: "us-west-2", Bucket: "bucket", Endpoint: bucket.URL, ForcePathStyle: true,
		Prefix: "prefix", PublicBaseURL: public.URL + "/public", AccessKeyID: "test-access", SecretAccessKey: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.List(t.Context(), "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("list %v %v", rows, err)
	}
	sr, _, err := s.OpenRange(t.Context(), rows[0].Path, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer sr.Close()
	b, err := io.ReadAll(sr)
	if string(b) != "bc" || err != nil {
		t.Fatalf("public read %q %v", b, err)
	}
}
