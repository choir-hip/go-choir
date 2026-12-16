package s3cold

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// EmptyPayloadSHA256 is the lowercase hex SHA-256 of a zero-byte body.
	EmptyPayloadSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	// UnsignedPayload is the SigV4 payload hash sentinel for unsigned payloads.
	UnsignedPayload = "UNSIGNED-PAYLOAD"
)

// SignRequest signs req using AWS Signature Version 4 for the S3 service.
func SignRequest(req *http.Request, cfg *Config, payloadSHA256 string, now time.Time) error {
	if req == nil || req.URL == nil {
		return fmt.Errorf("s3cold: nil request or URL")
	}
	if cfg == nil {
		return fmt.Errorf("s3cold: nil config")
	}
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" || cfg.Region == "" {
		return cfg.redactErr(fmt.Errorf("s3cold: incomplete credentials or region for signing"))
	}
	if payloadSHA256 == "" {
		payloadSHA256 = EmptyPayloadSHA256
	}

	t := now.UTC()
	amzDate := t.Format("20060102T150405Z")
	dateStamp := t.Format("20060102")

	host := req.Host
	if host == "" {
		host = req.URL.Host
		req.Host = host
	}
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadSHA256)
	if cfg.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", cfg.SessionToken)
	}

	canonicalURI := encodeS3Path(req.URL.Path)
	canonicalQuery := canonicalQueryString(req.URL.Query())
	canonicalHeaders, signedHeaders := buildCanonicalHeaders(req, host)

	canonicalReq := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadSHA256,
	}, "\n")

	crHash := sha256.Sum256([]byte(canonicalReq))
	scope := dateStamp + "/" + cfg.Region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(crHash[:]),
	}, "\n")

	signingKey := deriveSigningKey(cfg.SecretAccessKey, dateStamp, cfg.Region, "s3")
	sig := hmacSHA256(signingKey, stringToSign)
	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		cfg.AccessKeyID, scope, signedHeaders, hex.EncodeToString(sig))
	req.Header.Set("Authorization", auth)
	return nil
}

func deriveSigningKey(secretKey, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	return hmacSHA256(kService, "aws4_request")
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func buildCanonicalHeaders(req *http.Request, host string) (canonicalHeaders, signedHeaders string) {
	headers := map[string]string{
		"host": strings.TrimSpace(host),
	}
	if req.ContentLength > 0 {
		headers["content-length"] = strconv.FormatInt(req.ContentLength, 10)
	}
	for name, vals := range req.Header {
		lower := strings.ToLower(name)
		if lower == "authorization" || lower == "user-agent" {
			continue
		}
		if lower == "host" || lower == "content-type" || lower == "content-length" ||
			lower == "content-md5" || strings.HasPrefix(lower, "x-amz-") {
			normVals := make([]string, 0, len(vals))
			for _, v := range vals {
				normVals = append(normVals, collapseSpaces(v))
			}
			headers[lower] = strings.Join(normVals, ",")
		}
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)

	var canon strings.Builder
	for _, k := range names {
		canon.WriteString(k)
		canon.WriteByte(':')
		canon.WriteString(headers[k])
		canon.WriteByte('\n')
	}
	return canon.String(), strings.Join(names, ";")
}

func collapseSpaces(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteByte(c)
	}
	return b.String()
}

func canonicalQueryString(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	type kv struct{ k, v string }
	pairs := make([]kv, 0, len(q))
	for k, vals := range q {
		ek := uriEncode(k, true)
		if len(vals) == 0 {
			pairs = append(pairs, kv{k: ek, v: ""})
			continue
		}
		for _, v := range vals {
			pairs = append(pairs, kv{k: ek, v: uriEncode(v, true)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k != pairs[j].k {
			return pairs[i].k < pairs[j].k
		}
		return pairs[i].v < pairs[j].v
	})
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(p.k)
		b.WriteByte('=')
		b.WriteString(p.v)
	}
	return b.String()
}

// encodeS3Path encodes path for AWS S3 SigV4 CanonicalURI: slashes are kept,
// and every other byte outside unreserved [A-Za-z0-9-_.~] is percent-encoded.
func encodeS3Path(path string) string {
	if path == "" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return uriEncode(path, false)
}

func uriEncode(s string, encodeSlash bool) string {
	const hexChars = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' || (!encodeSlash && c == '/') {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexChars[c>>4])
		b.WriteByte(hexChars[c&0x0f])
	}
	return b.String()
}
