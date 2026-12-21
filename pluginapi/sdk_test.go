package pluginapi

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

type stubPlugin struct{}

func (stubPlugin) Hello() Hello {
	return Hello{Name: "stub", Version: "0.1", Match: []string{"example.com"}}
}
func (stubPlugin) Match(url string) (bool, error) {
	return strings.Contains(url, "example.com"), nil
}
func (stubPlugin) List(url string, config map[string]any) (ListResult, error) {
	return ListResult{Items: []Item{{ID: "a.bin", Name: "a.bin", Size: 12}}, TTLSec: 30}, nil
}
func (stubPlugin) Prepare(url, itemID string, config map[string]any) (PrepareResult, error) {
	return PrepareResult{URL: "https://cdn.example.com/" + itemID, Headers: map[string]string{"X-Token": "t"}, ExpiresAt: 99}, nil
}

func TestServeRoundTrip(t *testing.T) {
	in := strings.NewReader(
		`{"id":1,"method":"match","params":{"url":"https://example.com/x"}}` + "\n" +
			`{"id":2,"method":"list","params":{"url":"https://example.com/x"}}` + "\n" +
			`{"id":3,"method":"prepare","params":{"url":"https://example.com/x","item_id":"a.bin"}}` + "\n" +
			`{"id":4,"method":"probe","params":{"url":"https://example.com/x"}}` + "\n",
	)
	var out bytes.Buffer
	if err := ServeIO(stubPlugin{}, in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("got %d lines: %q", len(lines), out.String())
	}
	var hello Hello
	if err := json.Unmarshal([]byte(lines[0]), &hello); err != nil {
		t.Fatal(err)
	}
	if hello.Type != "hello" || hello.Name != "stub" || hello.Protocol != ProtocolVersion {
		t.Fatalf("hello = %+v", hello)
	}

	var matchResp Response
	if err := json.Unmarshal([]byte(lines[1]), &matchResp); err != nil {
		t.Fatal(err)
	}
	var mr MatchResult
	if err := json.Unmarshal(matchResp.Result, &mr); err != nil || !mr.Matched {
		t.Fatalf("match result: %s err=%v", matchResp.Result, err)
	}

	var listResp Response
	_ = json.Unmarshal([]byte(lines[2]), &listResp)
	var lr ListResult
	if err := json.Unmarshal(listResp.Result, &lr); err != nil || len(lr.Items) != 1 || lr.Items[0].ID != "a.bin" {
		t.Fatalf("list result: %s", listResp.Result)
	}

	var prepResp Response
	_ = json.Unmarshal([]byte(lines[3]), &prepResp)
	var pr PrepareResult
	if err := json.Unmarshal(prepResp.Result, &pr); err != nil || pr.URL != "https://cdn.example.com/a.bin" {
		t.Fatalf("prepare result: %s", prepResp.Result)
	}

	var probeResp Response
	_ = json.Unmarshal([]byte(lines[4]), &probeResp)
	if probeResp.Error == nil || !strings.Contains(probeResp.Error.Message, "probe not implemented") {
		t.Fatalf("expected probe not implemented, got %+v", probeResp)
	}
}
