package certificate

import "github.com/evcc-io/evcc/util"

// Certificate is a PEM encoded certificate and private key
type Certificate struct {
	Public  string `json:"public"`
	Private string `json:"private"`
}

// Redacted implements the redactor interface used by the tee publisher
func (c Certificate) Redacted() any {
	return Certificate{
		Public:  c.Public,
		Private: util.Masked(c.Private),
	}
}
