package gatewayruntime

import (
	"strings"
	"testing"
)

func TestStreamTerminal(t *testing.T) {
	const start = `data: {"type":"content_block_delta","delta":"partial","usage":{"input_tokens":10}}

`
	const done = "data: [DONE]\n\n"
	for name, tail := range map[string]string{
		"eof":      "",
		"object":   `data: {"error":{"message":"PRIVATE"}}` + "\n\n" + done,
		"broken":   "data: {\"error\":\n\n" + done,
		"event":    "event: error\ndata: {}\n\n" + done,
		"compact":  "data:{\"error\":true}\n\n" + done,
		"mismatch": `data: {"type":"error","delta":42}` + "\n\n" + done,
	} {
		t.Run(name, func(t *testing.T) {
			body := start + tail
			r, err := parseGatewaySSE(strings.NewReader(body), func(streamChunk) {})
			if err == nil || r != nil || strings.Contains(err.Error(), "PRIVATE") {
				t.Errorf("desk accepted %v err=%v", r, err)
			}
			v, err := readTextStream(t.Context(), strings.NewReader(body), func(string) {})
			if err == nil || v != nil || strings.Contains(err.Error(), "PRIVATE") {
				t.Errorf("voice accepted %v err=%v", v, err)
			}
		})
	}
	r, err := parseGatewaySSE(strings.NewReader(start+`data: {"error": null ,"usage":{"output_tokens":2}}`+"\n\n"+done), func(streamChunk) {})
	if err != nil || r.Usage.InputTokens != 10 || r.Usage.OutputTokens != 2 {
		t.Errorf("split counts %v %v", r, err)
	}
}
