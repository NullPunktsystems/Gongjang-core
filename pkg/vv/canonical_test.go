package vv

import "testing"

func TestCanonicalJSONSortsKeysAndNormalizesZero(t *testing.T) {
	t.Parallel()
	negZero := 0.0
	negZero = -negZero
	got, err := CanonicalJSON(map[string]any{"b": 1, "a": []any{2.5, negZero}, "c": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"a":[2.5,0],"b":1,"c":"x"}`; string(got) != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestCanonicalJSONRejectsUnmarshalable(t *testing.T) {
	t.Parallel()
	if _, err := CanonicalJSON(make(chan int)); err == nil {
		t.Fatal("want error")
	}
}
