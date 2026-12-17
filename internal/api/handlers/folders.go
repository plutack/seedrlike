package handlers

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/plutack/go-gofile/model"
	"github.com/plutack/seedrlike/internal/auth"
	"github.com/plutack/seedrlike/internal/core/upload"
	database "github.com/plutack/seedrlike/internal/database/sqlc"
	"github.com/plutack/seedrlike/views/components"
	"github.com/plutack/seedrlike/views/layouts"
)

func GetTorrentsFromDB(queries *database.Queries, rootFolderID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		varyAccept(w)
		if WantsJSON(r) {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		folderID := r.PathValue("ID")

		userID, _ := r.Context().Value(UserIDKey).(string)
		var userIDParam sql.NullString
		if userID != "" {
			userIDParam = sql.NullString{String: userID, Valid: true}
		}

		// Root-level items are stored under the placeholder parent id. Use a local
		// var for the parent lookup so we never mutate the captured rootFolderID
		// (the handler is built once; mutating it would corrupt later requests).
		parentFolderID := folderID
		if folderID == rootFolderID {
			parentFolderID = upload.RootFolderPlaceholder
		}
		options, err := components.ParseLibraryOptions(r.URL.Query())
		if err != nil {
			sendError(w, r, err.Error(), http.StatusBadRequest)
			return
		}
		r = r.WithContext(components.WithLibraryOptions(r.Context(), options))
		folderName := ""
		if parentFolderID == upload.RootFolderPlaceholder {
			folderName = "Home"
		} else if options.Query == "" {
			folder, folderErr := queries.GetFolderByID(r.Context(), folderID)
			if folderErr == sql.ErrNoRows || (folderErr == nil && folder.UserID.Valid && folder.UserID.String != userID) {
				sendError(w, r, "Folder not found", http.StatusNotFound)
				return
			}
			if folderErr != nil {
				sendError(w, r, "Failed to fetch folder", http.StatusInternalServerError)
				return
			}
			folderName = folder.Name
		}
		torrents, err := queries.GetLibraryContents(r.Context(), database.LibraryParams{
			ParentFolderID: parentFolderID, FolderID: parentFolderID, UserID: userIDParam,
			Query: options.Query, Sort: options.Sort, Order: options.Order,
		})

		slog.Debug("Fetching library contents", "operation", "list_library")

		// htmx navigations want only the list fragment; a direct browser visit
		// needs the full page (head/CSS/header) or it renders unstyled.
		// Pass the current folderID so the list's refresh targets THIS folder.
		isHTMX := r.Header.Get("HX-Request") == "true"

		if err != nil {
			slog.Error("Library request failed", "operation", "list_library", "reason", "database_query_failed", "error_type", fmt.Sprintf("%T", err))
			if WantsJSON(r) {
				sendResponse(w, http.StatusInternalServerError, errorResponse{"Unable to load library contents"})
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			if isHTMX {
				components.DownloadList(true, nil, folderID, userID != "").Render(r.Context(), w)
			} else {
				layouts.Base(true, nil, folderID, userID != "").Render(r.Context(), w)
			}
			return
		}

		if WantsJSON(r) {
			sendLibrary(w, r, torrents, parentFolderID, folderName, options)
			return
		}
		w.WriteHeader(http.StatusOK)
		if isHTMX {
			components.DownloadList(false, torrents, folderID, userID != "").Render(r.Context(), w)
			return
		}
		layouts.Base(false, torrents, folderID, userID != "").Render(r.Context(), w)
	}
}

func GetTorrentsFromDBHomepage(queries *database.Queries, rootFolderID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		varyAccept(w)
		if WantsJSON(r) {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		userID, _ := r.Context().Value(UserIDKey).(string)
		var userIDParam sql.NullString
		if userID != "" {
			userIDParam = sql.NullString{String: userID, Valid: true}
		}

		folderID := upload.RootFolderPlaceholder
		options, err := components.ParseLibraryOptions(r.URL.Query())
		if err != nil {
			sendError(w, r, err.Error(), http.StatusBadRequest)
			return
		}
		r = r.WithContext(components.WithLibraryOptions(r.Context(), options))
		torrents, err := queries.GetLibraryContents(r.Context(), database.LibraryParams{
			ParentFolderID: folderID, FolderID: folderID, UserID: userIDParam,
			Query: options.Query, Sort: options.Sort, Order: options.Order,
		})
		if err != nil {
			slog.Error("Library request failed", "operation", "list_library", "reason", "database_query_failed", "error_type", fmt.Sprintf("%T", err))
			if WantsJSON(r) {
				sendResponse(w, http.StatusInternalServerError, errorResponse{"Unable to load library contents"})
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			if r.Header.Get("HX-Request") == "true" {
				components.DownloadList(true, nil, rootFolderID, userID != "").Render(r.Context(), w)
			} else {
				layouts.Base(true, nil, rootFolderID, userID != "").Render(r.Context(), w)
			}
			return
		}

		if WantsJSON(r) {
			sendLibrary(w, r, torrents, folderID, "Home", options)
			return
		}
		if r.Header.Get("HX-Request") == "true" {
			components.DownloadList(false, torrents, rootFolderID, userID != "").Render(r.Context(), w)
			return
		}

		// Otherwise render the full page
		layouts.Base(false, torrents, rootFolderID, userID != "").Render(r.Context(), w)
	}
}

func DeleteContentFromDB(queries *database.Queries, gofileClient contentDeleter, db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		varyAccept(w)
		if WantsJSON(r) {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		userID, _ := r.Context().Value(UserIDKey).(string)
		contentID := r.PathValue("ID")
		q := r.URL.Query()
		contentType := q.Get("type")
		if userID == "" {
			sendError(w, r, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if contentType != "file" && contentType != "folder" {
			sendError(w, r, "Invalid content type", http.StatusBadRequest)
			return
		}
		if contentID == upload.RootFolderPlaceholder {
			sendError(w, r, "Cannot delete the library root", http.StatusForbidden)
			return
		}
		user, err := queries.GetUserByID(r.Context(), userID)
		if err != nil {
			sendError(w, r, "Failed to resolve user", http.StatusInternalServerError)
			return
		}
		owner, err := queries.GetLibraryContentOwner(r.Context(), contentID, contentType)
		if err == sql.ErrNoRows {
			sendError(w, r, "Content not found", http.StatusNotFound)
			return
		}
		if err != nil {
			sendError(w, r, "Failed to resolve content owner", http.StatusInternalServerError)
			return
		}
		if !auth.IsAdmin(user.Username) {
			if !owner.Valid || owner.String != userID {
				sendError(w, r, "Forbidden", http.StatusForbidden)
				return
			}
			if contentType == "folder" {
				owned, err := queries.LibrarySubtreeOwned(r.Context(), contentID, userID)
				if err != nil {
					sendError(w, r, "Failed to verify folder ownership", http.StatusInternalServerError)
					return
				}
				if !owned {
					sendError(w, r, "Folder contains content owned by another user", http.StatusForbidden)
					return
				}
			}
		}
		if !validateLibraryDeleteOptions(w, r) {
			return
		}
		// Authorization must finish before any destructive remote request.
		// Delete from Gofile first
		err = deleteRemoteContentConfirmed(gofileClient, []string{contentID})
		if err != nil {
			slog.Error("Content deletion failed", "operation", "delete_content", "reason", "remote_delete_failed", "error_type", fmt.Sprintf("%T", err))
		}
		slog.Info("Remote content deletion attempted", "operation", "delete_content")

		// Start a transaction
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			sendError(w, r, "Failed to start transaction", http.StatusInternalServerError)
			return
		}
		defer tx.Rollback()

		qtx := queries.WithTx(tx)

		if contentType == "folder" {
			// Get all folders to delete
			folderIDs, err := qtx.GetFoldersToDelete(r.Context(), contentID)
			if err != nil {
				sendError(w, r, "Failed to identify folders to delete", http.StatusInternalServerError)
				return
			}

			// Delete all files in those folders
			for _, folderID := range folderIDs {
				err = qtx.DeleteFilesByFolderIDs(r.Context(), folderID)
				if err != nil {
					sendError(w, r, "Failed to delete files", http.StatusInternalServerError)
					return
				}
			}

			// Delete all folders (in reverse order to handle parent-child relationships)
			for i := len(folderIDs) - 1; i >= 0; i-- {
				err = qtx.DeleteFolderByID(r.Context(), folderIDs[i])
				if err != nil {
					sendError(w, r, "Failed to delete folders", http.StatusInternalServerError)
					return
				}
			}
		} else if contentType == "file" {
			err = qtx.DeleteFileByID(r.Context(), contentID)
		} else {
			sendError(w, r, "Invalid content type", http.StatusBadRequest)
			return
		}

		if err != nil {
			sendError(w, r, "Database deletion failed", http.StatusInternalServerError)
			return
		}

		// Commit the transaction

		if err := tx.Commit(); err != nil {
			slog.Error("Content deletion failed", "operation", "delete_content", "reason", "transaction_commit_failed", "error_type", fmt.Sprintf("%T", err))
			sendError(w, r, "Failed to commit transaction", http.StatusInternalServerError)
			return
		}

		renderLibraryAfterDelete(w, r, queries)
	}
}

type contentDeleter interface {
	DeleteContent(...string) (model.DeleteContentResponse, error)
}

// The SDK does not turn API-level or per-item failures into Go errors. Require
// explicit confirmation for every item before removing local references.
func deleteRemoteContentConfirmed(client contentDeleter, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	response, err := client.DeleteContent(ids...)
	if err != nil {
		return fmt.Errorf("remote delete request failed: %w", err)
	}
	if response.Status != "ok" {
		return fmt.Errorf("remote delete not confirmed")
	}
	for _, id := range ids {
		item, ok := response.Data[id]
		if !ok || item.Status != "ok" {
			return fmt.Errorf("remote item deletion not confirmed")
		}
	}
	return nil
}

func DeleteStaleContentFromDB(queries *database.Queries, gofileClient contentDeleter, db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		varyAccept(w)
		if WantsJSON(r) {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		// Only authenticated users may clear stale content.
		userID, _ := r.Context().Value(UserIDKey).(string)
		if userID == "" {
			sendError(w, r, "Unauthorized", http.StatusUnauthorized)
			return
		}

		// Determine whether the logged-in user is the administrator.
		user, err := queries.GetUserByID(r.Context(), userID)
		if err != nil {
			sendError(w, r, "Failed to resolve user", http.StatusInternalServerError)
			return
		}
		isAdmin := auth.IsAdmin(user.Username)

		if !validateLibraryDeleteOptions(w, r) {
			return
		}
		// Fetch stale files and folders before deletion.
		// Admins wipe everything stale; regular users only clear their own content.
		var staleFiles, staleFolders []string
		if isAdmin {
			staleFiles, err = queries.GetOldFiles(r.Context())
			if err != nil {
				sendError(w, r, "Failed to fetch stale files", http.StatusInternalServerError)
				return
			}
			staleFolders, err = queries.GetOldFolders(r.Context())
			if err != nil {
				sendError(w, r, "Failed to fetch stale folders", http.StatusInternalServerError)
				return
			}
		} else {
			userIDParam := sql.NullString{String: userID, Valid: true}
			staleFiles, err = queries.GetOldFilesByUser(r.Context(), userIDParam)
			if err != nil {
				sendError(w, r, "Failed to fetch stale files", http.StatusInternalServerError)
				return
			}
			staleFolders, err = queries.GetOldFoldersByUser(r.Context(), userIDParam)
			if err != nil {
				sendError(w, r, "Failed to fetch stale folders", http.StatusInternalServerError)
				return
			}
		}

		// A stale owned folder can contain another user's content. Never pass such
		// a subtree to the remote recursive deletion API.
		if !isAdmin {
			safeFolders := make([]string, 0, len(staleFolders))
			for _, id := range staleFolders {
				owned, err := queries.LibrarySubtreeOwned(r.Context(), id, userID)
				if err != nil {
					sendError(w, r, "Failed to verify folder ownership", http.StatusInternalServerError)
					return
				}
				if owned && id != upload.RootFolderPlaceholder {
					safeFolders = append(safeFolders, id)
				}
			}
			staleFolders = safeFolders
		}
		// Remote deletion is best effort: attempt every batch, but always continue
		// local cleanup after authorization, including stale/already-removed items.
		if err = deleteRemoteContentConfirmed(gofileClient, staleFiles); err != nil {
			slog.Warn("Remote stale file deletion unconfirmed; continuing local cleanup", "operation", "delete_stale_files", "error_type", fmt.Sprintf("%T", err))
		}
		if err = deleteRemoteContentConfirmed(gofileClient, staleFolders); err != nil {
			slog.Warn("Remote stale folder deletion unconfirmed; continuing local cleanup", "operation", "delete_stale_folders", "error_type", fmt.Sprintf("%T", err))
		}

		// Start a transaction
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			sendError(w, r, "Failed to start transaction", http.StatusInternalServerError)
			return
		}
		defer tx.Rollback()
		qtx := queries.WithTx(tx)

		// Delete each stale folder as a subtree, removing children before their
		// parents so folder->folder foreign keys are never violated. A folder may
		// appear inside another stale folder's subtree, so track what's been
		// handled to avoid deleting it twice.
		deleted := make(map[string]bool)
		for _, staleFolderID := range staleFolders {
			if deleted[staleFolderID] {
				continue
			}

			// Returns the folder and all its descendants in parent->child order.
			subtree, err := qtx.GetFoldersToDelete(r.Context(), staleFolderID)
			if err != nil {
				libraryDeleteError(w, r, "Failed to identify subtree for folder", staleFolderID, err)
				return
			}

			// Remove the files in every folder of the subtree.
			for _, folderID := range subtree {
				if err := qtx.DeleteFilesByFolderIDs(r.Context(), folderID); err != nil {
					libraryDeleteError(w, r, "Failed to delete files in folder", folderID, err)
					return
				}
			}

			// Remove the folders child-first (reverse of parent->child order).
			for i := len(subtree) - 1; i >= 0; i-- {
				folderID := subtree[i]
				if folderID == upload.RootFolderPlaceholder || deleted[folderID] {
					continue
				}
				if err := qtx.DeleteFolderByID(r.Context(), folderID); err != nil {
					libraryDeleteError(w, r, "Failed to delete folder", folderID, err)
					return
				}
				deleted[folderID] = true
			}
		}

		// Delete any remaining stale files (e.g. files sitting directly in the
		// root folder, not under a stale folder). Files removed above are
		// already gone, so deleting by ID here is a harmless no-op for them.
		for _, fileID := range staleFiles {
			if err := qtx.DeleteFileByID(r.Context(), fileID); err != nil {
				libraryDeleteError(w, r, "Failed to delete file", fileID, err)
				return
			}
		}

		// Commit the transaction
		if err := tx.Commit(); err != nil {
			sendError(w, r, "Failed to commit transaction", http.StatusInternalServerError)
			return
		}

		renderLibraryAfterDelete(w, r, queries)
	}
}
