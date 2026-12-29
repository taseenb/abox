package box

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// status-doc.json has every key: the strict decode refuses a key Go lacks, the walk a field the runner does not write.
func TestStatusDocGoldenFillsEveryField(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "status-doc.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ReadStatusDoc(data)
	if err != nil {
		t.Fatalf("the golden does not decode into StatusDoc: %v", err)
	}
	var walk func(path string, v reflect.Value)
	walk = func(path string, v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				t.Errorf("%s is not in the golden", path)
				return
			}
			walk(path, v.Elem())
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				f := v.Type().Field(i)
				walk(path+"."+strings.Split(f.Tag.Get("json"), ",")[0], v.Field(i))
			}
		case reflect.Slice, reflect.Map:
			if v.Len() == 0 {
				t.Errorf("%s is empty in the golden", path)
				return
			}
			if v.Kind() == reflect.Slice {
				walk(path+"[0]", v.Index(0))
			} else {
				walk(path+"[]", v.MapIndex(v.MapKeys()[0]))
			}
		default:
			if v.IsZero() {
				t.Errorf("%s is not in the golden", path)
			}
		}
	}
	walk("status", reflect.ValueOf(doc))
}

func TestReadStatusDocNamesAnUnknownKey(t *testing.T) {
	for _, tc := range []struct{ doc, key string }{
		{`{"state":"idle","heartbeat":"x","bogus":1}`, `"bogus"`},
		{`{"state":"running","runs":[{"run_id":"r","extra":true}]}`, `"extra"`},
		{`{"sources":{"a":{"state":"ok","marks":{}}}}`, `"marks"`},
	} {
		_, err := ReadStatusDoc([]byte(tc.doc))
		if err == nil || !strings.Contains(err.Error(), "unknown key "+tc.key) {
			t.Errorf("%s: got %v, want the unknown key %s named", tc.doc, err, tc.key)
		}
	}
	if _, err := ReadStatusDoc([]byte(`{"state":7}`)); err == nil {
		t.Error("a value of the wrong type was accepted")
	}
	doc, err := ReadStatusDoc([]byte(`{"state":"idle","error":null,"last_outcome":null,"capacity":{"computed":null}}`))
	if err != nil || doc.Error != "" || doc.LastOutcome != nil || doc.Capacity.Computed != "" {
		t.Errorf("a null reads as the zero value: %+v %v", doc, err)
	}
}
