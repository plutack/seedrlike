package accounts

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	database "github.com/plutack/seedrlike/internal/database/sqlc"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
)

func TestStoreReadsExistingAccountsAndPreservesSchemaDefaults(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite::memory:"}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())
	if _, err := conn.Exec(ctx, `CREATE TABLE Users (ID CHAR(36) PRIMARY KEY, Username VARCHAR(255) NOT NULL UNIQUE, Password_Hash VARCHAR(255) NOT NULL, Created_At DATETIME DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO Users (ID, Username, Password_Hash) VALUES ('legacy', 'existing', 'existing-hash')`); err != nil {
		t.Fatal(err)
	}
	store := Store{}
	old, err := store.GetUserByUsername(ctx, "existing")
	if err != nil || old.ID != "legacy" || old.PasswordHash != "existing-hash" || !old.CreatedAt.Valid {
		t.Fatalf("existing account: %+v, %v", old, err)
	}
	if err := store.CreateUser(ctx, database.CreateUserParams{ID: "new", Username: "registered", PasswordHash: "new-hash"}); err != nil {
		t.Fatal(err)
	}
	created, err := store.GetUserByID(ctx, "new")
	if err != nil || created.Username != "registered" || created.PasswordHash != "new-hash" || !created.CreatedAt.Valid {
		t.Fatalf("new account: %+v, %v", created, err)
	}
	if _, err := store.GetUserByUsername(ctx, "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing account: %v", err)
	}
}
