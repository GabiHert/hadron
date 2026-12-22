package share_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/share"
	"github.com/GabiHert/hadron/internal/store"
)

func open(t *testing.T) (*store.Store, *share.Service, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hadron.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, &share.Service{Store: st}, path
}

func create(t *testing.T, st *store.Store, name string) domain.Workspace {
	t.Helper()
	w := domain.Workspace{Name: name, Color: "#24408e", Root: "/tmp/" + name}
	if err := st.Workspaces.Create(&w); err != nil {
		t.Fatal(err)
	}
	return w
}

func names(t *testing.T, s *share.Service) string {
	t.Helper()
	list, err := s.Shared()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, w := range list {
		out = append(out, w.Name)
	}
	return strings.Join(out, ",")
}

func refused(t *testing.T, s *share.Service, id string) {
	t.Helper()
	err := s.Check(id)
	if !errors.Is(err, share.ErrNotShared) || err.Error() != "that workspace is not available" {
		t.Errorf("Check(%q) = %v, want ErrNotShared alone", id, err)
	}
}

func TestEveryWorkspaceIsSharedUntilHidden(t *testing.T) {
	st, s, _ := open(t)
	if got, err := s.Shared(); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no workspaces: %#v, %v; want an empty list", got, err)
	}
	a, b := create(t, st, "Alpha"), create(t, st, "Bravo")
	if got := names(t, s); got != "Alpha,Bravo" {
		t.Fatalf("shared = %s", got)
	}
	if err := s.Check(a.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // twice is the same as once
		if err := s.SetHidden(b.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	if h, err := s.IsHidden(b.ID); err != nil || !h {
		t.Fatalf("IsHidden = %v, %v", h, err)
	}
	if got := names(t, s); got != "Alpha" {
		t.Fatalf("shared = %s", got)
	}
	refused(t, s, b.ID)
	create(t, st, "Charlie")
	if got := names(t, s); got != "Alpha,Charlie" {
		t.Fatalf("a new workspace must be shared: %s", got)
	}
	for i := 0; i < 2; i++ {
		if err := s.SetHidden(b.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	if got := names(t, s); got != "Alpha,Bravo,Charlie" {
		t.Fatalf("shared = %s", got)
	}
}

func TestSharedFollowsBoardOrderAndArchive(t *testing.T) {
	st, s, _ := open(t)
	a, _, c := create(t, st, "Alpha"), create(t, st, "Bravo"), create(t, st, "Charlie")
	if err := st.Workspaces.Move(c.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := names(t, s); got != "Charlie,Alpha,Bravo" {
		t.Fatalf("shared = %s", got)
	}
	a, _ = st.Workspaces.Get(a.ID)
	a.Archived = true
	if err := st.Workspaces.Update(&a); err != nil {
		t.Fatal(err)
	}
	if got := names(t, s); got != "Charlie,Bravo" {
		t.Fatalf("shared = %s", got)
	}
	refused(t, s, a.ID)
	refused(t, s, "")
	refused(t, s, "no-such-id")
}

func TestHideGoesAwayWithItsWorkspace(t *testing.T) {
	st, s, path := open(t)
	a := create(t, st, "Alpha")
	if err := s.SetHidden(a.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := st.Workspaces.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	refused(t, s, a.ID)
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM workspace_hidden`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows = %d, %v", n, err)
	}
	if err := s.SetHidden("no-such-id", true); err == nil {
		t.Fatal("hiding an unknown workspace succeeded")
	}
}

// An error reading the setting refuses and publishes nothing.
func TestStoreErrorsRefuse(t *testing.T) {
	t.Run("the hide setting cannot be read", func(t *testing.T) {
		st, s, path := open(t)
		a := create(t, st, "Alpha")
		db, err := sql.Open("sqlite3", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`DROP TABLE workspace_hidden`); err != nil {
			t.Fatal(err)
		}
		refused(t, s, a.ID)
		if got, err := s.Shared(); err == nil || len(got) != 0 {
			t.Fatalf("Shared = %v, %v; want an error and nothing", got, err)
		}
		if _, err := s.IsHidden(a.ID); err == nil {
			t.Fatal("IsHidden hid the error")
		}
	})
	t.Run("the database is closed", func(t *testing.T) {
		st, s, _ := open(t)
		a := create(t, st, "Alpha")
		st.Close()
		refused(t, s, a.ID)
		if got, err := s.Shared(); err == nil || len(got) != 0 {
			t.Fatalf("Shared = %v, %v", got, err)
		}
	})
}
