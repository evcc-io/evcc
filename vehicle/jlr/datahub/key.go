package datahub

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var pemRE = regexp.MustCompile(`-----BEGIN ([A-Z ]+)-----([\s\S]*?)-----END ([A-Z ]+)-----`)

// ParsePrivateKey parses an RSA private key given as PEM content or as path to a PEM file
func ParsePrivateKey(s string) (*rsa.PrivateKey, error) {
	s = strings.TrimSpace(s)

	if !strings.Contains(s, "-----BEGIN") {
		b, err := os.ReadFile(s)
		if err != nil {
			// the input may be key material, keep it out of the error
			return nil, errors.New("private key: neither PEM nor readable file")
		}
		s = string(b)
	}

	der, err := decodePEM(s)
	if err != nil {
		return nil, fmt.Errorf("private key: %w", err)
	}

	if key, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		if rsaKey, ok := key.(*rsa.PrivateKey); ok {
			return rsaKey, nil
		}
		return nil, errors.New("private key: not an RSA key")
	}

	key, err := x509.ParsePKCS1PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("private key: %w", err)
	}

	return key, nil
}

// decodePEM also accepts PEM content whose line breaks were replaced by spaces, e.g. when pasted into a single-line field
func decodePEM(s string) ([]byte, error) {
	if block, _ := pem.Decode([]byte(s)); block != nil {
		return block.Bytes, nil
	}

	m := pemRE.FindStringSubmatch(s)
	if m == nil {
		return nil, errors.New("invalid PEM")
	}

	return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(m[2]), ""))
}
