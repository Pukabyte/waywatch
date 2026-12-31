package backup

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// S3 is a folder in S3-compatible storage. Only PUT and DELETE of single
// objects are used, so this signs requests itself (AWS Signature Version 4)
// instead of bringing in an SDK.
type S3 struct {
	base                *url.URL
	region, key, secret string
	client              *http.Client
}

// Nothing in here needs percent-encoding, which the signature is picky about.
var plainPath = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*/?$`)

// NewS3 takes the address of the bucket, and a folder in it if wanted:
// https://s3.eu-central-1.amazonaws.com/bucket/folder.
func NewS3(rawURL, region, key, secret string) (*S3, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the storage address must look like https://host/bucket/folder")
	}
	if !plainPath.MatchString(u.EscapedPath()) {
		return nil, errors.New("bucket and folder names may only have letters, digits and . _ ~ -")
	}
	if key == "" || secret == "" {
		return nil, errors.New("the storage needs an access key and a secret key")
	}
	if region == "" {
		region = "us-east-1"
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return &S3{base: u, region: region, key: key, secret: secret, client: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // a signature is for one host
	}}, nil
}

// Target is the address of the folder.
func (s *S3) Target() string { return s.base.String() }

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// put uploads a file under its own name.
// shortcut: one request, which S3 limits to 5 GB; use a multipart upload when backups get larger.
func (s *S3) put(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return s.do(ctx, http.MethodPut, filepath.Base(path), f, size, hex.EncodeToString(h.Sum(nil)))
}

func (s *S3) delete(ctx context.Context, name string) error {
	return s.do(ctx, http.MethodDelete, name, nil, 0, emptySHA256)
}

func (s *S3) do(ctx context.Context, method, name string, body io.Reader, size int64, sum string) error {
	req, err := http.NewRequestWithContext(ctx, method, s.base.String()+"/"+name, body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("X-Amz-Content-Sha256", sum)
	s.sign(req, time.Now())
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 == 2 {
		return nil
	}
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if m := regexp.MustCompile(`<Code>([A-Za-z0-9]{1,60})</Code>`).FindSubmatch(answer); m != nil {
		return fmt.Errorf("the storage answered %d %s", res.StatusCode, m[1])
	}
	return fmt.Errorf("the storage answered %d", res.StatusCode)
}

func hmacSHA256(key []byte, msg string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(msg))
	return h.Sum(nil)
}

// sign adds an AWS Signature Version 4 over the host and all headers set so far.
func (s *S3) sign(req *http.Request, now time.Time) {
	stamp := now.UTC().Format("20060102T150405Z")
	day := stamp[:8]
	req.Header.Set("X-Amz-Date", stamp)
	names := []string{"host"}
	for n := range req.Header {
		names = append(names, strings.ToLower(n))
	}
	slices.Sort(names)
	var headers strings.Builder
	for _, n := range names {
		v := req.Header.Get(n)
		if n == "host" {
			v = req.URL.Host
		}
		headers.WriteString(n + ":" + strings.TrimSpace(v) + "\n")
	}
	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), "", headers.String(), signed, req.Header.Get("X-Amz-Content-Sha256")}, "\n")
	sum := sha256.Sum256([]byte(canonical))
	scope := day + "/" + s.region + "/s3/aws4_request"
	key := []byte("AWS4" + s.secret)
	for _, part := range []string{day, s.region, "s3", "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	sig := hex.EncodeToString(hmacSHA256(key, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+hex.EncodeToString(sum[:])))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.key+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
}
