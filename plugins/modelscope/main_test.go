package main

import "testing"

func TestParseRepoURL(t *testing.T) {
	repo, ok := parseRepoURL("https://modelscope.cn/models/deepseek-ai/DeepSeek-V4.1-Flash-1214")
	if !ok || repo.Kind != "models" || repo.Owner != "deepseek-ai" || repo.Name != "DeepSeek-V4.1-Flash-1214" || repo.Revision != "master" {
		t.Fatalf("model url: %+v %v", repo, ok)
	}
	repo, ok = parseRepoURL("https://www.modelscope.cn/datasets/DAGroup-PKU/HumanNet/files?revision=v1")
	if !ok || repo.Kind != "datasets" || repo.Owner != "DAGroup-PKU" || repo.Name != "HumanNet" || repo.Revision != "v1" {
		t.Fatalf("dataset url: %+v %v", repo, ok)
	}
	if _, ok := parseRepoURL("https://example.com/models/a/b"); ok {
		t.Fatal("non-modelscope url should not match")
	}
	if _, ok := parseRepoURL("https://modelscope.cn/studios/a/b"); ok {
		t.Fatal("studio url should not match")
	}
}

func TestBlobsFromFiles(t *testing.T) {
	items := blobsFromFiles([]map[string]any{
		{"Type": "tree", "Path": "data"},
		{"Type": "blob", "Path": "data/a.bin", "Size": float64(12)},
		{"Type": "blob", "Name": "README.md", "Size": float64(101537926640)},
	})
	if len(items) != 2 || items[0].ID != "data/a.bin" || items[1].ID != "README.md" {
		t.Fatalf("items = %+v", items)
	}
	if items[1].Size != 101537926640 {
		t.Fatalf("large size truncated: %d", items[1].Size)
	}
}

func TestPrepareURL(t *testing.T) {
	p := &modelscopePlugin{}
	got, err := p.Prepare("https://modelscope.cn/models/deepseek-ai/DeepSeek-V4.1-Flash-1214", "config.json", map[string]any{"token": "ms-test"})
	if err != nil {
		t.Fatal(err)
	}
	if got.URL == "" || got.Headers["Authorization"] != "Bearer ms-test" {
		t.Fatalf("prepare = %+v", got)
	}
}
