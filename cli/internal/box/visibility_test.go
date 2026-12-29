package box

import (
	"reflect"
	"testing"
	"time"
)

func TestVisibilityMix(t *testing.T) {
	known := map[string]string{"o/a": "public", "o/b": "private", "o/c": "private"}
	pub, priv := VisibilityMix([]string{"o/A", "o/b", "o/unknown"}, known)
	if !reflect.DeepEqual(pub, []string{"o/A"}) || !reflect.DeepEqual(priv, []string{"o/b"}) {
		t.Errorf("mixed: %v %v", pub, priv)
	}
	if pub, priv := VisibilityMix([]string{"o/b", "o/c"}, known); pub != nil || len(priv) != 2 {
		t.Errorf("private only: %v %v", pub, priv)
	}
}

func TestVisibilityFile(t *testing.T) {
	at := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
	data := MergeVisibility(nil, map[string]string{"o/a": "public"}, at)
	data = MergeVisibility(data, map[string]string{"o/b": "private", "o/a": "private"}, at.Add(time.Hour))
	want := "{\n  \"schema\": 1,\n  \"repos\": {\n    \"o/a\": {\n      \"visibility\": \"private\",\n      \"checked\": \"2026-11-16T09:00:00Z\"\n    },\n" +
		"    \"o/b\": {\n      \"visibility\": \"private\",\n      \"checked\": \"2026-11-16T09:00:00Z\"\n    }\n  }\n}\n"
	if string(data) != want {
		t.Errorf("file:\n%s", data)
	}
	if got := ReadVisibility(data); !reflect.DeepEqual(got, map[string]string{"o/a": "private", "o/b": "private"}) {
		t.Errorf("read %v", got)
	}
	if got := ReadVisibility([]byte("{ broken")); len(got) != 0 {
		t.Errorf("broken %v", got)
	}
	if got := MergeVisibility([]byte("{ broken"), map[string]string{"o/c": "public"}, at); string(got) == "" || ReadVisibility(got)["o/c"] != "public" {
		t.Errorf("over a broken file: %s", got)
	}
}
