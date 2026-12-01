package androidcore

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/store"
)

func TestLibraryIPCRevisionAndIndependentConfig(t *testing.T) {
	st, err := store.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	service := appcore.NewLibraryService(st, false)
	_, configRevision := st.ConfigSnapshot()
	request := func(operation string, value any) coreipc.Message {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return coreipc.Message{Operation: operation, Payload: data}
	}
	page, err := libraryCommand(request("library.page", library.PageRequest{Collection: "sites"}), service, nil)
	if err != nil {
		t.Fatal(err)
	}
	revision := page.(library.Page).Revision
	for _, bad := range []uint64{0, revision + 1} {
		_, err := libraryCommand(request("library.mutate", map[string]any{"expectedLibraryRevision": bad, "mutation": library.Mutation{Operation: "site.upsert", ID: "site", URL: "https://portal.test/"}}), service, nil)
		if !errors.Is(err, library.ErrConflict) {
			t.Fatal("remote unchecked mutation", err)
		}
	}
	result, err := libraryCommand(request("library.mutate", map[string]any{"expectedLibraryRevision": revision, "mutation": library.Mutation{Operation: "site.upsert", ID: "site", URL: "https://portal.test/"}}), service, nil)
	if err != nil || result.(appcore.LibraryStatus).Revision != revision+1 {
		t.Fatal(result, err)
	}
	_, after := st.ConfigSnapshot()
	if after != configRevision {
		t.Fatal("library changed config revision")
	}
	_, err = libraryCommand(request("library.page", library.PageRequest{Collection: "sites", Revision: revision}), service, nil)
	if !errors.Is(err, library.ErrConflict) {
		t.Fatal("stale page succeeded", err)
	}
	if _, err := libraryCommand(coreipc.Message{Operation: "library.mutate", Payload: json.RawMessage(`{"expectedLibraryRevision":1,"mutation":{"operation":"recent.clear","unknown":true}}`)}, service, nil); !errors.Is(err, coreipc.ErrProtocol) {
		t.Fatal("unknown mutation fields accepted", err)
	}
}
