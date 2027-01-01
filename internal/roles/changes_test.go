package roles

import (
	"context"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
)

func TestChangeIsCheckedBeforeAnyoneIsAsked(t *testing.T) {
	for name, tc := range map[string]struct {
		change Change
		ok     bool
	}{
		"version":            {Change{Role: "ops", Kind: ChangeVersion, Content: "a\r\nb", Reason: "r"}, true},
		"permission":         {Change{Role: "ops", Kind: ChangePermission, Tools: []string{"ping"}, Reason: "r"}, true},
		"no reason":          {Change{Role: "ops", Kind: ChangeVersion, Content: "a", Reason: "  "}, false},
		"empty content":      {Change{Role: "ops", Kind: ChangeVersion, Reason: "r"}, false},
		"content too long":   {Change{Role: "ops", Kind: ChangeVersion, Content: strings.Repeat("가", MaxContent+1), Reason: "r"}, false},
		"bad role":           {Change{Role: "Ops", Kind: ChangeVersion, Content: "a", Reason: "r"}, false},
		"unknown kind":       {Change{Role: "ops", Kind: "route", Reason: "r"}, false},
		"grade out of range": {Change{Role: "ops", Kind: ChangePermission, Grades: map[string]int{"x": 3}, Reason: "r"}, false},
	} {
		got, err := CheckChange(tc.change)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", name, err)
		}
		if name == "version" && got.Content != "a\nb" {
			t.Errorf("content not normalized: %q", got.Content)
		}
	}
}

func TestNarrows(t *testing.T) {
	current := Permission{Tools: []string{"ping", "session_list"}, Grades: map[string]int{"ops": 1}}
	for name, tc := range map[string]struct {
		next Permission
		want bool
	}{
		"same":           {current, true},
		"fewer tools":    {Permission{Tools: []string{"ping"}, Grades: map[string]int{"ops": 1}}, true},
		"lower grade":    {Permission{Tools: current.Tools}, true},
		"new tool":       {Permission{Tools: []string{"ping", "session_write"}}, false},
		"higher grade":   {Permission{Tools: current.Tools, Grades: map[string]int{"new-work": 1}}, false},
		"nothing at all": {Permission{}, true},
	} {
		if got := Narrows(current, tc.next); got != tc.want {
			t.Errorf("%s: Narrows = %v", name, got)
		}
	}
}

func TestApprovedChangeIsClaimedAppliedAndSettled(t *testing.T) {
	stub := &sqlStub{affected: 1}
	c := Change{ID: 5, Role: "ops", Kind: ChangeVersion, Base: 2, Content: "새 지침", Reason: strings.Repeat("이", 300), ProposedBy: "session s-1"}
	if err := NewStore(stub).ApplyChange(context.Background(), c, ChangePending); err != nil {
		t.Fatal(err)
	}
	if len(stub.statements) != 3 {
		t.Fatalf("%d statements", len(stub.statements))
	}
	if got := stub.params[0][1:3]; got[0] != ChangePending || got[1] != ChangeApplying {
		t.Errorf("claim = %v", got)
	}
	if !strings.Contains(stub.statements[1], "INSERT INTO role_version") || stub.params[1][1] != int64(2) {
		t.Errorf("apply = %s %v", stub.statements[1], stub.params[1])
	}
	if note := stub.params[1][3].(string); len([]rune(note)) > maxNote || !strings.HasPrefix(note, "변경 제안 #5: ") {
		t.Errorf("note = %q", note)
	}
	if got := stub.params[2][2]; got != ChangeApplied {
		t.Errorf("settled as %v", got)
	}
}

func TestChangeWhoseBaseMovedFails(t *testing.T) {
	stub := &sqlStub{affected: 1}
	store := NewStore(stub)
	c := Change{ID: 6, Role: "ops", Kind: ChangePermission, Base: 3, Reason: "r"}
	// SavePermission sees no row inserted when the base moved: the stub answers
	// 0 rows for the insert only.
	store.sql = &movedBase{sqlStub: stub}
	if err := store.ApplyChange(context.Background(), c, ChangePending); err != nil {
		t.Fatal(err)
	}
	if got := stub.params[len(stub.params)-1][2]; got != ChangeFailed {
		t.Errorf("settled as %v", got)
	}
}

// movedBase answers no row for a permission insert, as the role database does
// when another revision was saved since the proposal.
type movedBase struct{ *sqlStub }

func (m *movedBase) SQLExec(ctx context.Context, database, statement string, params []any) (*opensearch.SQLExecResult, error) {
	result, err := m.sqlStub.SQLExec(ctx, database, statement, params)
	if err == nil && strings.Contains(statement, "INSERT INTO role_permission") {
		result = &opensearch.SQLExecResult{}
	}
	return result, err
}
