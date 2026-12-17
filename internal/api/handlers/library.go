package handlers

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"

	"github.com/plutack/seedrlike/internal/core/upload"
	database "github.com/plutack/seedrlike/internal/database/sqlc"
	"github.com/plutack/seedrlike/internal/media"
	"github.com/plutack/seedrlike/views/components"
)

type libraryItem struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	DateAdded   string `json:"dateAdded"`
	DownloadURL string `json:"downloadUrl"`
	MediaURL    string `json:"mediaUrl,omitempty"`
}

type libraryResponse struct {
	FolderID      string        `json:"folderId"`
	FolderName    string        `json:"folderName"`
	Query         string        `json:"query"`
	Sort          string        `json:"sort"`
	Order         string        `json:"order"`
	Authenticated bool          `json:"authenticated"`
	IsAdmin       bool          `json:"isAdmin"`
	Items         []libraryItem `json:"items"`
}

func sendLibrary(w http.ResponseWriter, r *http.Request, rows []database.GetFolderContentsRow, folderID, folderName string, options components.LibraryOptions) {
	items := make([]libraryItem, 0, len(rows))
	for _, row := range rows {
		item := libraryItem{ID: row.ID, Type: row.Type, Name: row.Name, Size: row.Size, DateAdded: row.DateAdded}
		switch row.Type {
		case "folder":
			item.DownloadURL = "https://gofile.io/d/" + url.PathEscape(row.ID)
		case "file":
			item.DownloadURL, _ = media.DownloadURL(row.Server, row.ID, row.Name)
			if _, playable := media.Detect(row.Name); playable {
				item.MediaURL = "/media/" + url.PathEscape(row.ID)
			}
		}
		items = append(items, item)
	}
	a := requestAuth(r)
	sendResponse(w, http.StatusOK, libraryResponse{FolderID: folderID, FolderName: folderName, Query: options.Query, Sort: options.Sort, Order: options.Order, Authenticated: a.Authenticated, IsAdmin: a.IsAdmin, Items: items})
}

func validateLibraryDeleteOptions(w http.ResponseWriter, r *http.Request) bool {
	// The HTML fallback keeps its existing post-commit refresh behavior. JSON
	// requests must not fail input validation after a mutation has committed.
	if WantsJSON(r) {
		if _, err := components.ParseLibraryOptions(r.URL.Query()); err != nil {
			sendResponse(w, http.StatusBadRequest, errorResponse{err.Error()})
			return false
		}
	}
	return true
}

func libraryDeleteError(w http.ResponseWriter, r *http.Request, message, id string, err error) {
	if WantsJSON(r) {
		sendResponse(w, http.StatusInternalServerError, errorResponse{message})
		return
	}
	http.Error(w, fmt.Sprintf("%s %s: %v", message, id, err), http.StatusInternalServerError)
}

func renderLibraryAfterDelete(w http.ResponseWriter, r *http.Request, queries *database.Queries) {
	options, err := components.ParseLibraryOptions(r.URL.Query())
	if err != nil {
		sendError(w, r, err.Error(), http.StatusBadRequest)
		return
	}
	userID, _ := r.Context().Value(UserIDKey).(string)
	folderID := r.URL.Query().Get("folder")
	if folderID == "" {
		folderID = upload.RootFolderPlaceholder
	}
	folderName := "Home"
	if folderID != upload.RootFolderPlaceholder {
		folder, err := queries.GetFolderByID(r.Context(), folderID)
		if err == sql.ErrNoRows || (err == nil && folder.UserID.Valid && folder.UserID.String != userID) {
			// Cleanup may have deleted the folder being viewed. The mutation has
			// already committed: render the accessible root instead of reporting
			// a successful deletion as a failed request.
			folderID = upload.RootFolderPlaceholder
			err = nil
			if !WantsJSON(r) {
				w.Header().Set("HX-Replace-Url", "/?"+options.Values().Encode())
			}
		} else if err == nil {
			folderName = folder.Name
		}
		if err != nil {
			sendError(w, r, "Failed to resolve folder", http.StatusInternalServerError)
			return
		}
	}
	ctx := components.WithLibraryOptions(r.Context(), options)
	torrents, err := queries.GetLibraryContents(ctx, database.LibraryParams{
		ParentFolderID: folderID, FolderID: folderID, UserID: sql.NullString{String: userID, Valid: userID != ""},
		Query: options.Query, Sort: options.Sort, Order: options.Order,
	})
	if WantsJSON(r) {
		if err != nil {
			sendResponse(w, http.StatusInternalServerError, errorResponse{"Unable to refresh library contents after deletion"})
			return
		}
		sendLibrary(w, r, torrents, folderID, folderName, options)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
	}
	components.DownloadList(err != nil, torrents, folderID, userID != "").Render(ctx, w)
}
