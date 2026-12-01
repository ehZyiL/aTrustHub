package androidcore

import (
	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/library"
)

// The connection validates instance/run identity before dispatch. Library
// revisions are independent of config revisions and never grant network scope.
func libraryCommand(request coreipc.Message, service *appcore.LibraryService, objects *coreipc.Objects) (any, error) {
	switch request.Operation {
	case "library.page":
		var page library.PageRequest
		if err := coreipc.Decode(request.Payload, &page); err != nil {
			return nil, err
		}
		return service.Page(page)
	case "library.mutate":
		var input struct {
			ExpectedLibraryRevision uint64           `json:"expectedLibraryRevision"`
			Mutation                library.Mutation `json:"mutation"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, err
		}
		if input.ExpectedLibraryRevision == 0 {
			return nil, library.ErrConflict
		}
		return service.Mutate(input.ExpectedLibraryRevision, input.Mutation)
	case "library.import_legacy":
		var input struct {
			ExpectedLibraryRevision uint64 `json:"expectedLibraryRevision"`
			ObjectID                string `json:"objectId"`
		}
		if err := coreipc.Decode(request.Payload, &input); err != nil {
			return nil, err
		}
		if input.ExpectedLibraryRevision == 0 {
			return nil, library.ErrConflict
		}
		data, err := objects.Take(input.ObjectID)
		if err != nil {
			return nil, err
		}
		var legacy library.LegacyAndroid
		if err := coreipc.DecodeObject(data, &legacy); err != nil {
			return nil, err
		}
		return service.ImportAndroid(input.ExpectedLibraryRevision, legacy)
	case "library.retry":
		err := service.Retry()
		return service.Status(), err
	default:
		return nil, coreipc.ErrProtocol
	}
}
