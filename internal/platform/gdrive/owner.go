package gdrive

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// errNoOwner means Drive named no single owner: not a My Drive file, which the
// bot never makes. The caller cannot tell whose the file is and must not touch it.
var errNoOwner = errors.New("gdrive: file has no single owner")

// Owner returns the permissionId of the file's owner, the account that holds it
// in My Drive; compare it with the connection's own (about.get). The field mask
// asks for nothing else, no names or emails. A missing file is ErrFileNotFound,
// a trashed one ErrFileTrashed.
func (s *Service) Owner(ctx context.Context, userID, fileID string) (string, error) {
	httpc, err := s.client(ctx, userID)
	if err != nil {
		return "", err
	}
	var meta struct {
		Trashed bool `json:"trashed"`
		Owners  []struct {
			PermissionID string `json:"permissionId"`
		} `json:"owners"`
	}
	u := s.baseURL + "/drive/v3/files/" + url.PathEscape(fileID) + "?fields=owners(permissionId),trashed"
	if err := s.do(ctx, "files.owner", httpc, http.MethodGet, u, "", nil, &meta); err != nil {
		return "", fileErr("drive get owner", err)
	}
	if meta.Trashed {
		return "", ErrFileTrashed
	}
	if len(meta.Owners) != 1 || meta.Owners[0].PermissionID == "" {
		return "", errNoOwner
	}
	return meta.Owners[0].PermissionID, nil
}
