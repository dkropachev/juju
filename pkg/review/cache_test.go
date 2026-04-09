package review

import "testing"

func TestCacheStoresJSONAndBytesInSQLite(t *testing.T) {
	cache, err := NewCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	type payload struct {
		Name string `json:"name"`
	}
	if err := cache.SaveJSON("artifacts/repo/test.json", payload{Name: "alpha"}); err != nil {
		t.Fatal(err)
	}
	var got payload
	ok, err := cache.LoadJSON("artifacts/repo/test.json", &got)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || got.Name != "alpha" {
		t.Fatalf("unexpected cached json: ok=%v got=%#v", ok, got)
	}
	if err := cache.SaveBytes("raw/blob.bin", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	data, ok, err := cache.LoadBytes("raw/blob.bin")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || string(data) != "hello" {
		t.Fatalf("unexpected cached bytes: ok=%v data=%q", ok, string(data))
	}
}
