package handlers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/plutack/seedrlike/internal/core/upload"
	database "github.com/plutack/seedrlike/internal/database/sqlc"
)

type refreshConnector struct{ state *refreshState }
type refreshState struct {
	rootRead  bool
	lookupErr error
	items     [][]driver.Value
	deleted   bool
	committed bool
}
type refreshConn struct{ state *refreshState }

func (c refreshConnector) Connect(context.Context) (driver.Conn, error) {
	return &refreshConn{c.state}, nil
}
func (refreshConnector) Driver() driver.Driver { return staleCleanupDriver{} }
func (*refreshConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (*refreshConn) Close() error                { return nil }
func (c *refreshConn) Begin() (driver.Tx, error) { return c, nil }
func (c *refreshConn) Commit() error             { c.state.committed = true; return nil }
func (*refreshConn) Rollback() error             { return nil }
func (c *refreshConn) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if strings.Contains(q, "DeleteFileByID") && len(args) == 1 && args[0].Value == "file-id" {
		c.state.deleted = true
		return driver.RowsAffected(1), nil
	}
	return nil, errors.New("unexpected mutation")
}
func (c *refreshConn) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(q, "GetUserByID") && len(args) == 1 && args[0].Value == "owner" {
		return &staleCleanupRows{columns: []string{"id", "password_hash", "created_at", "username"}, values: [][]driver.Value{{"owner", "private-hash", time.Unix(0, 0), "user"}}}, nil
	}
	if strings.HasPrefix(q, "SELECT User_ID FROM Files") && len(args) == 1 && args[0].Value == "file-id" {
		return &staleCleanupRows{columns: []string{"User_ID"}, values: [][]driver.Value{{"owner"}}}, nil
	}
	if strings.Contains(q, "GetFolderByID") {
		if c.state.lookupErr != nil {
			return nil, c.state.lookupErr
		}
		return &staleCleanupRows{columns: []string{"ID"}}, nil
	}
	if strings.Contains(q, "SELECT type, ID, Name") {
		c.state.rootRead = true
		return &staleCleanupRows{columns: []string{"type", "ID", "Name", "Size", "Date_Added", "Server"}, values: c.state.items}, nil
	}
	return nil, errors.New("unexpected query")
}
func TestPostDeleteMissingFolderFallsBackToRoot(t *testing.T) {
	state := &refreshState{}
	db := sql.OpenDB(refreshConnector{state})
	defer db.Close()
	r := httptest.NewRequest("DELETE", "/contents?folder=deleted&q=sample&sort=name&order=asc", nil)
	r = r.WithContext(context.WithValue(r.Context(), UserIDKey, "owner"))
	w := httptest.NewRecorder()
	renderLibraryAfterDelete(w, r, database.New(db))
	if w.Code != 200 || !state.rootRead {
		t.Fatalf("expected successful root refresh: status=%d root=%v body=%s", w.Code, state.rootRead, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("HX-Replace-Url"), "q=sample") {
		t.Fatal("root URL should preserve search options")
	}
	if !strings.Contains(w.Body.String(), "/contents/"+upload.RootFolderPlaceholder) {
		t.Fatal("root not rendered")
	}
	if strings.Contains(w.Body.String(), "Folder not found") {
		t.Fatal("committed deletion reported failure")
	}
}
func TestLibraryDeleteJSONCommitAndRefresh(t *testing.T) {
	state := &refreshState{}
	db := sql.OpenDB(refreshConnector{state})
	defer db.Close()
	remote := &staleContentDeleter{results: []staleDeleteResult{{response: staleDeleteResponse("ok", map[string]string{"file-id": "ok"})}}}
	r := jsonRequest(http.MethodDelete, "/contents/file-id?type=file&folder=removed&q=sample&sort=name", nil)
	r.SetPathValue("ID", "file-id")
	r = r.WithContext(context.WithValue(r.Context(), UserIDKey, "owner"))
	var library libraryResponse
	w := assertJSON(t, DeleteContentFromDB(database.New(db), remote, db), r, http.StatusOK, &library)
	if !state.deleted || !state.committed || !state.rootRead || len(remote.calls) != 1 || len(remote.calls[0]) != 1 || remote.calls[0][0] != "file-id" {
		t.Fatalf("deletion didn't complete: %+v %v", state, remote.calls)
	}
	if library.FolderID != upload.RootFolderPlaceholder || library.Query != "sample" || library.Order != "asc" || library.Items == nil || w.Header().Get("HX-Replace-Url") != "" {
		t.Fatalf("wrong JSON refresh: %s", w.Body)
	}
}

func TestPostDeleteFolderDatabaseErrorStillFails(t *testing.T) {
	state := &refreshState{lookupErr: errors.New("database unavailable")}
	db := sql.OpenDB(refreshConnector{state})
	defer db.Close()
	w := httptest.NewRecorder()
	renderLibraryAfterDelete(w, httptest.NewRequest("DELETE", "/contents?folder=existing", nil), database.New(db))
	if w.Code != 500 || state.rootRead {
		t.Fatalf("database error hidden: %d", w.Code)
	}
}
