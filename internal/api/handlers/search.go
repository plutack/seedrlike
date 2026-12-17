package handlers

import (
	"bytes"
	"net/http"
	"strings"

	"go.laravel.com/web"

	"github.com/plutack/seedrlike/internal/core/search"
	"github.com/plutack/seedrlike/views/components"
)

// SearchHandler serves live torrent-search results by querying the external
// torrengo service and rendering them as an HTML fragment for HTMX.
type SearchHandler struct {
	client *search.Client
}

func NewSearchHandler(c *search.Client) *SearchHandler {
	return &SearchHandler{client: c}
}

type searchResponse struct {
	Results      []search.Result `json:"results"`
	MatchedQuery string          `json:"matched_query"`
}

func searchJSON(status int, data any) *web.Response {
	return web.JSON(data).WithStatus(status).WithHeader("Vary", "Accept").WithHeader("X-Content-Type-Options", "nosniff")
}

// Search handles GET /search. The query arrives either as ?q= or, because the
// shared search input is named "magnet-link" for the magnet POST form, as
// ?magnet-link=. Magnet links and short queries render nothing.
func (h *SearchHandler) Search(r *web.Request) *web.Response {
	var input struct {
		Query  string `json:"q"`
		Magnet string `json:"magnet-link"`
	}
	wantsJSON := WantsJSON(r.Request)
	if err := r.QueryInto(&input); err != nil {
		if wantsJSON {
			return searchJSON(http.StatusBadRequest, errorResponse{"Invalid search query"})
		}
		return web.Fail(err).WithHeader("Vary", "Accept")
	}
	q := input.Query
	if q == "" {
		q = input.Magnet
	}
	q = strings.TrimSpace(q)
	if len(q) < 3 || search.IsMagnet(q) {
		if wantsJSON {
			return searchJSON(http.StatusOK, searchResponse{Results: []search.Result{}})
		}
		return web.HTML("").WithHeader("Vary", "Accept")
	}

	out, err := h.client.Search(r, q)
	if wantsJSON {
		if err != nil {
			return searchJSON(http.StatusBadGateway, errorResponse{"Search is temporarily unavailable. Please try again."})
		}
		results := out.Results
		if results == nil {
			results = []search.Result{}
		}
		return searchJSON(http.StatusOK, searchResponse{Results: results, MatchedQuery: out.MatchedQuery})
	}
	fragment := components.SearchResults(out.Results, out.MatchedQuery, err != nil)
	var html bytes.Buffer
	if err := fragment.Render(r, &html); err != nil {
		return web.Fail(err).WithHeader("Vary", "Accept")
	}
	return web.HTML(html.String()).WithHeader("Vary", "Accept")
}
