package handlers

import (
	"database/sql"
	"net/http"

	"go.laravel.com/web"
)

// Health checks the same pool used by the worker and HTTP handlers.
func Health(pool *sql.DB) web.Handler {
	return func(r *web.Request) *web.Response {
		if err := pool.PingContext(r); err != nil {
			return web.JSON(healthStatus{Status: "error", Database: "inactive"}).WithStatus(http.StatusInternalServerError)
		}
		return web.JSON(healthStatus{Status: "ok", Database: "active"})
	}
}

type healthStatus struct {
	Status   string `json:"status"`
	Database string `json:"database"`
}
