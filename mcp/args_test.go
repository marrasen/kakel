package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestABadArgumentIsNamed(t *testing.T) {
	for _, tc := range []struct {
		args string
		says string
	}{
		{`{"pane":"1.1","lines":"50"}`, `"lines" has to be an integer`},
		{`{"pane":"1.1","steps":"until"}`, `"steps" has to be an array`},
		{`{"pane":"1.1","timeout":120000}`, `"timeout"`},
	} {
		answers := talk(t, &fakePanes{code: "gt1-2222-abc", screen: "$ "}, useCode,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_keys","arguments":`+tc.args+`}}`)
		got := answers[1]
		if got.Error == nil || !strings.Contains(got.Error.Message, tc.says) {
			raw, _ := json.Marshal(got)
			t.Errorf("%s was answered %s, want it to say %s", tc.args, raw, tc.says)
		}
	}
}
