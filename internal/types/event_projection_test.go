package types

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestEventProjectionBoundsAndPrivacy(t *testing.T) {
	now := time.Now()
	good := EventProjection{SchemaVersion: EventProjectionSchemaV1, EventID: "ev-0123456789abcdef0123", ComputerID: "paper", Title: "Harbor", BeatSlug: "us_politics", SourceCaptureIDs: []string{"cap"}, FirstSeenAt: now, UpdatedAt: now, Status: "published"}
	if err := ValidateEventProjection(good); err != nil {
		t.Fatal(err)
	}
	reject := func(e EventProjection) {
		t.Helper()
		if ValidateEventProjection(NormalizeEventProjection(e)) == nil {
			t.Fatal(e)
		}
	}
	wm := good
	wm.EventID = "wm:capture:outcome:obj:choir.web_capture:paper:cap"
	if err := ValidateEventProjection(wm); err != nil {
		t.Fatal(err)
	}
	wm.EventID = "wm:capture:outcome:owner_private:secret"
	reject(wm)
	for i := 0; i < reflect.TypeOf(good).NumField(); i++ {
		e := good
		v := reflect.ValueOf(&e).Elem().Field(i)
		switch v.Kind() {
		case reflect.String:
			v.SetString("owner_private:x")
		case reflect.Slice:
			v.Set(reflect.ValueOf([]string{"owner_private:x"}))
		default:
			continue
		}
		reject(e)
	}
	for _, s := range []string{"\nHarbor", "a\x00b", strings.Repeat("界", 257)} {
		e := good
		e.Title = s
		reject(e)
	}
	e := good
	e.StoryDocumentIDs = make([]string, 33)
	reject(e)
}
