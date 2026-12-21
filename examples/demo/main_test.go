package main

import "testing"

func TestMatchAndList(t *testing.T) {
	p := demoPlugin{}
	ok, err := p.Match("https://plugin.example/pack")
	if err != nil || !ok {
		t.Fatalf("match demo url: %v %v", ok, err)
	}
	ok, err = p.Match("https://example.com/pack")
	if err != nil || ok {
		t.Fatalf("non-demo url should not match: %v %v", ok, err)
	}
	got, err := p.List("https://plugin.example/pack", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Items[0].ID != "64k.bin" || got.Items[1].ID != "1m.bin" {
		t.Fatalf("items = %+v", got.Items)
	}
}

func TestPrepare(t *testing.T) {
	p := demoPlugin{}
	got, err := p.Prepare("https://plugin.example/pack", "64k.bin", map[string]any{"token": "demo-token"})
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://speed.cloudflare.com/__down?bytes=65536" {
		t.Fatalf("url = %s", got.URL)
	}
	if got.Headers["X-Token"] != "demo-token" {
		t.Fatalf("headers = %+v", got.Headers)
	}
	if _, err := p.Prepare("https://plugin.example/pack", "missing.bin", nil); err == nil {
		t.Fatal("unknown file should fail")
	}
}
