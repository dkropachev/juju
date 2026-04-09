package tools

import "testing"

func TestProgramAttemptStoreRecordAndGet(t *testing.T) {
	store, err := NewProgramAttemptStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item := ProgramAttempt{
		ID:       "prog-1",
		ToolName: "tool_proxy",
		Outcome:  ProgramAttemptValidated,
		Summary:  "ok",
	}
	if err := store.Record(item); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get("prog-1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.ID != "prog-1" || got.Outcome != ProgramAttemptValidated {
		t.Fatalf("unexpected program attempt: %#v", got)
	}
}

func TestProgramAttemptStoreFilters(t *testing.T) {
	store, err := NewProgramAttemptStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	allowWrite := true
	if err := store.Record(ProgramAttempt{ID: "prog-1", ToolName: "tool_proxy", Outcome: ProgramAttemptValidated, AllowWrite: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.Record(ProgramAttempt{ID: "prog-2", ToolName: "tool_proxy", Outcome: ProgramAttemptRuntimeFailed, AllowWrite: false}); err != nil {
		t.Fatal(err)
	}
	items, err := store.List(ProgramAttemptFilter{Outcome: ProgramAttemptValidated, AllowWrite: &allowWrite})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "prog-1" {
		t.Fatalf("unexpected filtered items: %#v", items)
	}
}
