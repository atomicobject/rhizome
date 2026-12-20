package ghsource

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStrictJSONDecoderRejectsMalformedInputs(t *testing.T) {
	t.Parallel()
	valid, err := decodeStrictJSON([]byte(`{"id":42,"ok":true,"arr":[1,2],"nested":{"k":"v"}}`), DefaultMaxJSONDepth)
	if err != nil {
		t.Fatalf("expected valid json, got %v", err)
	}
	obj, ok := asObject(valid)
	if !ok {
		t.Fatalf("expected object")
	}
	id, ok := strictInt64(obj["id"])
	if !ok || id != 42 {
		t.Fatalf("expected strictInt64=42, got %d (%v)", id, ok)
	}
	if _, ok := strictInt64(obj["ok"]); ok {
		t.Fatal("bool must not satisfy strictInt64")
	}
	if _, ok := strictInt64(json.Number("1.0")); ok {
		t.Fatal("float 1.0 must not satisfy strictInt64")
	}
	if _, ok := strictInt64(json.Number("1e2")); ok {
		t.Fatal("scientific 1e2 must not satisfy strictInt64")
	}

	deep := strings.Repeat(`{"a":`, 35) + `1` + strings.Repeat(`}`, 35)
	cases := []struct {
		name string
		raw  []byte
	}{
		{"invalid_utf8", []byte{0xff, 0xfe}},
		{"duplicate_key", []byte(`{"id":1,"id":2}`)},
		{"nested_duplicate_key", []byte(`{"a":{"x":1,"x":2}}`)},
		{"too_deep", []byte(deep)},
		{"trailing_garbage", []byte(`{"id":1}{}`)},
		{"nan_constant", []byte(`{"x":NaN}`)},
		{"not_json", []byte(`{not-json`)},
	}
	for _, tc := range cases {
		if _, err := decodeStrictJSON(tc.raw, DefaultMaxJSONDepth); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}
