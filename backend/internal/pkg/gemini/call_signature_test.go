package gemini

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRestoreCallSignatures(t *testing.T) {
	const (
		call = `{"type":"tool_use","id":"1","name":"a","input":{"n":12345678901234567890}}`
		user = `{"role":"user","content":"gemini-call:7:x"}`
	)
	thought := func(signature string) string {
		return `{"type":"thinking","thinking":"Hm.","signature":"` + signature + `"}`
	}
	request := func(blocks string) string {
		return `{"model":"m","messages":[` + user + `,{"role":"assistant","content":[` + blocks + `]}, ` + user + `]}`
	}
	signed := `{"signature":"s/g+A==",` + call[1:]
	mine, others := thought(WrapCallSignature(7, "s/g+A==")), thought(WrapCallSignature(8, "sigB"))

	for name, test := range map[string]struct{ blocks, want string }{
		"this account's call":          {mine + "," + call, thought("") + "," + signed},
		"another account's call":       {others + "," + call, thought("") + "," + call},
		"only the call right after it": {mine + "," + call + "," + call, thought("") + "," + signed + "," + call},
		"the last signature counts":    {mine + "," + others + "," + call, thought("") + "," + thought("") + "," + call},
		"a call with its own":          {mine + "," + signed, thought("") + "," + signed},
		"no call":                      {mine, thought("")},
		"signature of Claude":          {thought("EoYB") + "," + call, thought("EoYB") + "," + call},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, request(test.want), string(RestoreCallSignatures([]byte(request(test.blocks)), 7)))
		})
	}
}
