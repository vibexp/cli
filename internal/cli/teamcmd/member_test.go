package teamcmd

import (
	"net/http"
	"strings"
	"testing"

	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/exitcode"
)

// Fabricated.
const (
	userA   = "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
	userB   = "2b3c4d5e-6f7a-4b8c-9d0e-1f2a3b4c5d6e"
	members = `{"members":[{"user_id":"` + userA + `","email":"ada@example.com","name":"Ada","role":"member","joined_at":"2026-12-20T00:00:00Z"},` +
		`{"user_id":"` + userB + `","email":"bob@example.com","name":"Bob","role":"member","joined_at":"2026-12-20T00:00:00Z"}]}`
)

func TestMemberAddPostsUserIDsAndRole(t *testing.T) {
	var seen []request
	srv := fakeServer(t, http.StatusCreated, members, &seen)
	out, code, err := runTeam(t, srv, config.Runtime{Team: teamID, Format: "json"}, "member", "add", userA, userB, "--role", "member")
	if code != 0 {
		t.Fatalf("exit = %d, err = %v", code, err)
	}
	if len(seen) != 1 || seen[0].method != http.MethodPost || seen[0].path != "/api/v1/teams/"+teamID+"/members" {
		t.Fatalf("requests = %+v, want one POST /api/v1/teams/%s/members", seen, teamID)
	}
	want := `{"role":"member","user_ids":["` + userA + `","` + userB + `"]}`
	if got := bodyJSON(t, seen[0].body); got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
	if strings.TrimSpace(out) != members {
		t.Errorf("json output = %q, want the raw response", out)
	}
}

func TestMemberAddTSVListsTheAddedMembers(t *testing.T) {
	var seen []request
	srv := fakeServer(t, http.StatusCreated, members, &seen)
	out, code, err := runTeam(t, srv, config.Runtime{Team: teamID}, "member", "add", userA, userB, "--role", "admin")
	if code != 0 {
		t.Fatalf("exit = %d, err = %v", code, err)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("tsv lines = %q, want one per member", lines)
	}
	want := userA + "\tAda\tada@example.com\tmember\t2026-12-20T00:00:00Z"
	if lines[0] != want {
		t.Errorf("first row = %q, want %q", lines[0], want)
	}
}

func TestMemberAddUsageErrorsSendNoRequest(t *testing.T) {
	tooMany := make([]string, maxMembersPerAdd+1)
	for i := range tooMany {
		tooMany[i] = userA
	}
	tests := []struct {
		name string
		rt   config.Runtime
		args []string
		want string
	}{
		{"owner role", config.Runtime{Team: teamID}, []string{userA, "--role", "owner"}, "member or admin"},
		{"missing role", config.Runtime{Team: teamID}, []string{userA}, "--role"},
		{"no users", config.Runtime{Team: teamID}, []string{"--role", "member"}, "user ids"},
		{"blank user", config.Runtime{Team: teamID}, []string{" ", "--role", "member"}, "UUID"},
		{"non-UUID user", config.Runtime{Team: teamID}, []string{"ada", "--role", "member"}, "UUID"},
		{"too many users", config.Runtime{Team: teamID}, append(tooMany, "--role", "member"), "1-50"},
		{"no team", config.Runtime{}, []string{userA, "--role", "member"}, "--team"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var seen []request
			srv := fakeServer(t, http.StatusCreated, members, &seen)
			_, code, err := runTeam(t, srv, tc.rt, append([]string{"member", "add"}, tc.args...)...)
			if code != exitcode.UsageErr {
				t.Fatalf("exit = %d, want %d (err = %v)", code, exitcode.UsageErr, err)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to mention %q", err, tc.want)
			}
			if len(seen) != 0 {
				t.Errorf("sent %d request(s), want none", len(seen))
			}
		})
	}
}

func TestMemberAddForbiddenIsAuthError(t *testing.T) {
	var seen []request
	srv := fakeServer(t, http.StatusForbidden,
		`{"title":"Forbidden","status":403,"detail":"insufficient permissions","request_id":"req-403-fabricated"}`, &seen)
	_, code, err := runTeam(t, srv, config.Runtime{Team: teamID}, "member", "add", userA, "--role", "member")
	if code != exitcode.AuthErr {
		t.Fatalf("exit = %d, want %d (err = %v)", code, exitcode.AuthErr, err)
	}
	// The team-creation hint belongs to create only.
	if strings.Contains(err.Error(), createForbidden) {
		t.Errorf("member add must not claim the org-admin create requirement: %v", err)
	}
}
