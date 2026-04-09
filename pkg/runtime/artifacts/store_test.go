package artifacts

import (
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestStorePersistsArtifactsInSQLite(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref, err := store.PutText(domain.NewConversationID(), "read", map[string]string{"tool": "read"}, "a\nb\nc\nd\ne\nf\ng\nh\n")
	if err != nil {
		t.Fatal(err)
	}
	gotRef, content, err := store.GetText(ref.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if gotRef.Handle != ref.Handle || !strings.Contains(content, "a\nb\nc") {
		t.Fatalf("unexpected stored artifact: ref=%#v content=%q", gotRef, content)
	}
	_, excerpt, err := store.ReadSlice(ref.Handle, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(excerpt, "... [4 lines omitted] ...") {
		t.Fatalf("unexpected excerpt: %q", excerpt)
	}
}
