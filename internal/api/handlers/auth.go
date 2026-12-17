package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/plutack/seedrlike/internal/auth"
	database "github.com/plutack/seedrlike/internal/database/sqlc"
	"github.com/plutack/seedrlike/views/components"
	"github.com/plutack/seedrlike/views/layouts"
)

type Accounts interface {
	GetUserByUsername(context.Context, string) (database.User, error)
	CreateUser(context.Context, database.CreateUserParams) error
}

type AuthHandler struct {
	queries Accounts
}

func NewAuthHandler(q Accounts) *AuthHandler {
	return &AuthHandler{
		queries: q,
	}
}

type authResponse struct {
	Authenticated bool   `json:"authenticated"`
	IsAdmin       bool   `json:"isAdmin"`
	Username      string `json:"username,omitempty"`
}

func requestAuth(r *http.Request) authResponse {
	id, _ := r.Context().Value(UserIDKey).(string)
	admin, _ := r.Context().Value(AdminKey).(bool)
	return authResponse{Authenticated: id != "", IsAdmin: id != "" && admin}
}

func authFailure(w http.ResponseWriter, r *http.Request, status int, message string) {
	if WantsJSON(r) {
		sendResponse(w, status, errorResponse{message})
		return
	}
	components.AuthError(message).Render(r.Context(), w)
}

func (a *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	varyAccept(w)
	if WantsJSON(r) {
		w.Header().Set("Cache-Control", "no-store")
	}
	if err := r.ParseForm(); err != nil {
		sendError(w, r, "Invalid form data", http.StatusBadRequest)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")

	if username == "" || password == "" {
		authFailure(w, r, http.StatusBadRequest, "Username and password required")
		return
	}

	// Check if user exists
	_, err := a.queries.GetUserByUsername(r.Context(), username)
	if err == nil {
		authFailure(w, r, http.StatusConflict, "User already exists")
		return
	} else if err != sql.ErrNoRows {
		slog.Error("Registration lookup failed", "operation", "register_user", "reason", "database_query_failed", "error_type", fmt.Sprintf("%T", err))
		authFailure(w, r, http.StatusInternalServerError, "Internal server error")
		return
	}

	hashedPassword, err := auth.HashPassword(password)
	if err != nil {
		authFailure(w, r, http.StatusInternalServerError, "Error creating user")
		return
	}

	userID := uuid.New().String()
	err = a.queries.CreateUser(r.Context(), database.CreateUserParams{
		ID:           userID,
		Username:     username,
		PasswordHash: hashedPassword,
	})

	if err != nil {
		authFailure(w, r, http.StatusInternalServerError, "Error creating user")
		return
	}

	// Registration starts a normal browser session; remember-me is login-only.
	if err := setAuthCookie(w, r, userID, false); err != nil {
		authFailure(w, r, http.StatusInternalServerError, "Error logging in")
		return
	}

	authSuccess(w, r, http.StatusCreated, username)
}

func (a *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	varyAccept(w)
	if WantsJSON(r) {
		w.Header().Set("Cache-Control", "no-store")
	}
	if err := r.ParseForm(); err != nil {
		authFailure(w, r, http.StatusBadRequest, "Invalid form data")
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")

	user, err := a.queries.GetUserByUsername(r.Context(), username)
	if err != nil {
		if err == sql.ErrNoRows {
			authFailure(w, r, http.StatusUnauthorized, "Invalid credentials")
		} else {
			slog.Error("Login lookup failed", "operation", "login_user", "reason", "database_query_failed", "error_type", fmt.Sprintf("%T", err))
			authFailure(w, r, http.StatusInternalServerError, "Internal server error")
		}
		return
	}

	if !auth.CheckPasswordHash(password, user.PasswordHash) {
		authFailure(w, r, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	if err := setAuthCookie(w, r, user.ID, r.FormValue("remember_me") == "on"); err != nil {
		authFailure(w, r, http.StatusInternalServerError, "Error logging in")
		return
	}

	authSuccess(w, r, http.StatusOK, user.Username)
}

// setAuthCookie keeps cookie persistence and the signed token lifetime together.
func setAuthCookie(w http.ResponseWriter, r *http.Request, userID string, remember bool) error {
	duration := auth.SessionTokenDuration
	if remember {
		duration = auth.RememberTokenDuration
	}
	token, err := auth.GenerateTokenWithDuration(userID, duration)
	if err != nil {
		return err
	}
	cookie := &http.Cookie{
		Name: "token", Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	}
	if remember {
		// Use the signed expiry, rather than a second clock reading.
		claims, err := auth.ValidateToken(token)
		if err != nil {
			return err
		}
		cookie.Expires = claims.ExpiresAt.Time
		cookie.MaxAge = int(duration / time.Second)
	}
	http.SetCookie(w, cookie)
	return nil
}

func authSuccess(w http.ResponseWriter, r *http.Request, status int, username string) {
	if WantsJSON(r) {
		sendResponse(w, status, authResponse{Authenticated: true, IsAdmin: auth.IsAdmin(username), Username: username})
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	varyAccept(w)
	if WantsJSON(r) {
		w.Header().Set("Cache-Control", "no-store")
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "token",
		Value:    "",
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		Path:     "/",
	})

	if WantsJSON(r) {
		sendResponse(w, http.StatusOK, authResponse{})
		return
	}
	w.Header().Set("HX-Redirect", "/")
	w.WriteHeader(http.StatusOK)
}

func (a *AuthHandler) LoginPage(w http.ResponseWriter, r *http.Request) {
	varyAccept(w)
	if WantsJSON(r) {
		w.Header().Set("Cache-Control", "no-store")
		sendResponse(w, http.StatusOK, requestAuth(r))
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		components.AuthModal(true).Render(r.Context(), w)
		return
	}
	layouts.AuthLayout(components.AuthModal(true)).Render(r.Context(), w)
}

func (a *AuthHandler) RegisterPage(w http.ResponseWriter, r *http.Request) {
	varyAccept(w)
	if WantsJSON(r) {
		w.Header().Set("Cache-Control", "no-store")
		sendResponse(w, http.StatusOK, requestAuth(r))
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		components.AuthModal(false).Render(r.Context(), w)
		return
	}
	layouts.AuthLayout(components.AuthModal(false)).Render(r.Context(), w)
}

type contextKey string

const UserIDKey contextKey = "userID"

func AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("token")
		if err != nil {
			if err == http.ErrNoCookie {
				// No token, proceed without user in context (guest)
				next.ServeHTTP(w, r)
				return
			}
			sendError(w, r, "Bad Request", http.StatusBadRequest)
			return
		}

		claims, err := auth.ValidateToken(cookie.Value)
		if err != nil {
			// Invalid token, proceed as guest (or ask to re-login?)
			// For now, proceed as guest.
			next.ServeHTTP(w, r)
			return
		}

		ctx := context.WithValue(r.Context(), UserIDKey, claims.UserID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
