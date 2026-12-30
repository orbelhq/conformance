package checks

import (
	"encoding/base64"
	"testing"
)

// TestSignsTheExampleOfTheRFC signs the request of RFC 9421, B.2.5.
func TestSignsTheExampleOfTheRFC(t *testing.T) {
	secret, err := base64.StdEncoding.DecodeString(
		"uzvJfB4u3N0Jy4T7NZ75MDVcr8zSTInedJtkgcu46YW4XByzNJjxBdtjUkdJPBtbmHhIDi6pcl8jsasjlTMtDQ==",
	)
	if err != nil {
		t.Fatal(err)
	}

	base := signatureBase(
		[]string{"date", "@authority", "content-type"},
		map[string]string{
			"date": "Tue, 20 Apr 2021 02:07:55 GMT", "@authority": "example.com", "content-type": "application/json",
		},
		`("date" "@authority" "content-type");created=1618884473;keyid="test-shared-secret"`,
	)

	signed := base64.StdEncoding.EncodeToString(hmacSHA256(string(secret), base))
	if signed != "pxcQw6G3AjtMBQjwo8XzkZf/bws5LelbaMk5rGIGtE8=" {
		t.Errorf("the signature is %s", signed)
	}
}
