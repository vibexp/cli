package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoDeprecatedTeamInvitationEndpoints guards the move to organization
// invitations (platform v0.22.0): no CLI code may build a
// /teams/{id}/invitations path or call the deprecated generated operations.
//
// The "/invitations" ban is deliberately broad, because paths are built by
// concatenation and a literal /teams/{id}/invitations never appears in source.
// Narrow it to the team paths when organization invitation commands
// (/api/v1/organizations/{id}/invitations) are added.
func TestNoDeprecatedTeamInvitationEndpoints(t *testing.T) {
	banned := []string{"/invitations", "SendTeamInvitations", "ListTeamInvitations", "RevokeTeamInvitation"}
	root := filepath.Join("..") // internal/
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, b := range banned {
			if strings.Contains(string(src), b) {
				t.Errorf("%s references deprecated team invitation endpoint %q", path, b)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
