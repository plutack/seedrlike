package api

import (
	"net/http"
	"os"
	"strings"

	"github.com/plutack/seedrlike/frontend"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/plutack/seedrlike/internal/api/handlers"
	"github.com/plutack/seedrlike/internal/core/search"
	"github.com/plutack/seedrlike/internal/database/accounts"
	"github.com/plutack/seedrlike/internal/observability"
	"github.com/plutack/seedrlike/views/assets"
)

func (s *Server) routes(router *routing.Router, _ *config.Config) {
	router.Handle("GET /workspace-assets/assets/{path...}", frontend.Assets()).Name("workspace.assets")
	router.Handle("/assets/{path...}", observability.Route("/assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(assets.Assets)))))

	// Raw routes preserve the HTMX bodies and headers, the upload limits, and
	// byte streaming. The JWT and origin policy apply inside this group only.
	browser := router.Middleware(
		web.WrapMiddleware(handlers.AuthMiddleware),
		web.WrapMiddleware(handlers.SameOriginMiddleware),
		web.WrapMiddleware(handlers.AdminContextMiddleware(s.dbQueries)),
	)
	register := func(method, path, name string, handler http.HandlerFunc) {
		pattern := path
		if method != "" {
			pattern = method + " " + path
		}
		if method == http.MethodGet && (name == "library.index" || name == "library.show" || name == "login" || name == "register" || name == "settings.show" || name == "settings.verify" || name == "admin.dashboard") {
			handler = browserPage(handler)
		}
		browser.Handle(pattern, observability.Route(path, handler)).Name(name).Timeout(0)
	}

	downloads := handlers.NewDownloadHandler(s.queue)
	downloads.SetPreviewClient(s.previewClient)
	media := handlers.NewMediaHandler(s.dbQueries)
	settings := handlers.NewSettingsHandler(s.db)
	admin := handlers.NewAdminHandler(s.dbQueries, s.queue, s.jobStore, s.dataDir)
	auth := handlers.NewAuthHandler(accounts.Store{})
	search := handlers.NewSearchHandler(search.New(os.Getenv("TORRENTGO_URL"), os.Getenv("TORRENTGO_USERNAME"), os.Getenv("TORRENTGO_PASSWORD")))

	register("GET", "/", "library.index", handlers.GetTorrentsFromDBHomepage(s.dbQueries, s.rootFolderID))
	register("GET", "/contents/{ID}", "library.show", handlers.GetTorrentsFromDB(s.dbQueries, s.rootFolderID))
	register("DELETE", "/contents/{ID}", "library.delete", handlers.DeleteContentFromDB(s.dbQueries, s.gofileClient, s.db))
	register("DELETE", "/contents", "library.cleanup", handlers.DeleteStaleContentFromDB(s.dbQueries, s.gofileClient, s.db))
	browser.Get("/search", observed(search.Search)).Name("search.index").Timeout(0)
	register("POST", "/downloads", "downloads.create", downloads.CreateNewDownload)
	register("POST", "/downloads/preview", "downloads.preview", downloads.Preview)
	register("POST", "/downloads/torrent", "downloads.upload", downloads.UploadTorrent)
	register("DELETE", "/downloads/{ID}", "downloads.cancel", downloads.StopDownload)
	register("GET", "/media/{ID}", "media.show", media.Metadata)
	register("GET", "/media/{ID}/stream", "media.stream", media.Stream)
	register("GET", "/login", "login", auth.LoginPage)
	register("POST", "/login", "login.store", auth.Login)
	register("GET", "/register", "register", auth.RegisterPage)
	register("POST", "/register", "register.store", auth.Register)
	register("POST", "/logout", "logout", auth.Logout)
	register("GET", "/settings", "settings.show", settings.Settings)
	register("POST", "/settings", "settings.save", settings.Save)
	register("GET", "/settings/verify", "settings.verify", settings.Verify)
	register("POST", "/settings/verify", "settings.verify.confirm", settings.Verify)
	register("POST", "/settings/test", "settings.test", settings.Test)
	register("GET", "/admin", "admin.dashboard", admin.Dashboard)
	register("", "/ws", "downloads.live", handlers.UpgradeRequest(s.websocketManager))
	router.Get("/health", observed(handlers.Health(s.db))).Name("health").Timeout(0)
}

func browserPage(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !handlers.WantsJSON(r) && strings.Contains(r.Header.Get("Accept"), "text/html") && r.Header.Get("HX-Request") != "true" {
			w.Header().Add("Vary", "Accept, HX-Request")
			frontend.Workspace(w, r)
			return
		}
		handler(w, r)
	}
}

func observed(handler web.Handler) web.Handler {
	return func(r *web.Request) *web.Response {
		observability.SetRoute(r, r.Route().URI)
		return handler(r)
	}
}
