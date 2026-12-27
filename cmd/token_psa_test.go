package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPsaAuthCode(t *testing.T) {
	const code = "0d6f2b8a-3c4e-4f5a-9b7c-1e2d3f4a5b6c"
	for _, in := range []string{
		code,
		"  " + code + "\n",
		"mymap://oauth2redirect/de?code=" + code,
		"mymopsdk://oauth2redirect/de?code=" + code + "&iss=https%3A%2F%2Fidpcvs.opel.com%3A443%2Fam%2Foauth2",
	} {
		require.Equal(t, code, psaAuthCode(in), in)
	}
}
