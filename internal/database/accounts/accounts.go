// Package accounts maps existing Seedrlike accounts onto Laravel Go models.
package accounts

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"go.laravel.com/model"

	database "github.com/plutack/seedrlike/internal/database/sqlc"
)

type User struct {
	ID           string     `db:"ID" json:"id"`
	Username     string     `db:"Username" json:"username"`
	PasswordHash string     `db:"Password_Hash" json:"-"`
	CreatedAt    *time.Time `db:"Created_At,default" json:"created_at"`
}

func (User) TableName() string { return "Users" }

type Store struct{}

func (Store) GetUserByID(ctx context.Context, id string) (database.User, error) {
	return find(model.Query[User]().WhereEq("ID", id).First(ctx))
}

func (Store) GetUserByUsername(ctx context.Context, username string) (database.User, error) {
	return find(model.Query[User]().WhereEq("Username", username).First(ctx))
}

func (Store) CreateUser(ctx context.Context, user database.CreateUserParams) error {
	return model.Create(ctx, &User{ID: user.ID, Username: user.Username, PasswordHash: user.PasswordHash})
}

func find(user User, err error) (database.User, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return database.User{}, sql.ErrNoRows
	}
	if err != nil {
		return database.User{}, err
	}
	u := database.User{ID: user.ID, Username: user.Username, PasswordHash: user.PasswordHash}
	if user.CreatedAt != nil {
		u.CreatedAt = sql.NullTime{Time: *user.CreatedAt, Valid: true}
	}
	return u, nil
}
