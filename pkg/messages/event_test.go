package messages

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func validate(t *testing.T, raw []byte) error {
	t.Helper()
	file, err := os.Open("../../api/events.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	document, err := jsonschema.UnmarshalJSON(file)
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	if err := compiler.AddResource("events.json", document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("events.json")
	if err != nil {
		t.Fatal(err)
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return schema.Validate(instance)
}

func TestEventFollowsTheSchema(t *testing.T) {
	id := uuid.MustParse("019b5170-0a00-7000-8000-00000000000a")
	when := time.Date(2026, 12, 24, 15, 0, 0, 123456000, time.FixedZone("BRT", -3*60*60))
	alert := json.RawMessage(`{"id":"019b5170-0a00-7000-8000-00000000000b","rule":"pass_through","subject_user_id":"019b5170-0a00-7000-8000-00000000000c","transaction_ids":[],"detected_at":"2026-12-24T18:00:00Z"}`)
	approval := json.RawMessage(`{"request_id":"019b5170-0a00-7000-8000-00000000000b","admin_id":"019b5170-0a00-7000-8000-00000000000c","approved_at":"2026-12-24T18:00:00Z"}`)
	for _, tc := range []struct {
		name  string
		event Event
		want  string
	}{
		{"from the core", Event{ID: id, Seq: 42, Type: "core.reversal_approval.recorded.v1", OccurredAt: when, TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", Data: approval},
			`{"id":"019b5170-0a00-7000-8000-00000000000a","seq":42,"type":"core.reversal_approval.recorded.v1","occurred_at":"2026-12-24T18:00:00.123456Z","trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","data":` + string(approval) + `}`},
		{"without seq and trace", Event{ID: id, Type: "risk.alert.raised.v1", OccurredAt: when, Data: alert},
			`{"id":"019b5170-0a00-7000-8000-00000000000a","seq":null,"type":"risk.alert.raised.v1","occurred_at":"2026-12-24T18:00:00.123456Z","trace_id":null,"data":` + string(alert) + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.event)
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != tc.want {
				t.Errorf("got  %s\nwant %s", raw, tc.want)
			}
			if err := validate(t, raw); err != nil {
				t.Error(err)
			}
			var back Event
			if err := json.Unmarshal(raw, &back); err != nil {
				t.Fatal(err)
			}
			if back.ID != tc.event.ID || back.Seq != tc.event.Seq || back.Type != tc.event.Type || back.TraceID != tc.event.TraceID ||
				!back.OccurredAt.Equal(tc.event.OccurredAt) || !bytes.Equal(back.Data, tc.event.Data) {
				t.Errorf("read back as %+v", back)
			}
		})
	}
}
