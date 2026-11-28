// Package handler adapts HTTP to the service layer. No database imports belong here.
package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/rahulyadav/vendor-payout/internal/domain"
	"github.com/rahulyadav/vendor-payout/internal/service"
)

const MaxUploadBytes int64 = 16 << 20

type Handler struct {
	service   *service.Service
	logger    *slog.Logger
	staticDir string
}

func New(svc *service.Service, logger *slog.Logger, staticDir string) *echo.Echo {
	h := &Handler{service: svc, logger: logger, staticDir: staticDir}
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.HTTPErrorHandler = h.handleError
	e.Use(middleware.Recover(), middleware.RequestID(), middleware.Secure())
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			started := time.Now()
			if strings.HasPrefix(c.Request().URL.Path, "/api/") || strings.HasPrefix(c.Request().URL.Path, "/payouts") || strings.HasPrefix(c.Request().URL.Path, "/shipments") {
				c.Response().Header().Set("Cache-Control", "no-store")
			}
			err := next(c)
			if err != nil {
				c.Error(err)
			}
			logger.Info("http_request", "method", c.Request().Method, "path", c.Request().URL.Path, "status", c.Response().Status,
				"request_id", c.Response().Header().Get(echo.HeaderXRequestID), "duration_ms", time.Since(started).Milliseconds())
			return nil
		}
	})
	for _, prefix := range []string{"", "/api"} {
		e.POST(prefix+"/shipments/upload", h.upload)
		e.POST(prefix+"/payouts/calculate", h.calculate)
		e.GET(prefix+"/payouts", h.list)
		e.POST(prefix+"/payouts/:id/approve", h.transition("approve"))
		e.POST(prefix+"/payouts/:id/send", h.transition("send"))
	}
	e.GET("/health/live", func(c echo.Context) error { return c.JSON(http.StatusOK, map[string]string{"status": "ok"}) })
	e.GET("/health/ready", func(c echo.Context) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
		defer cancel()
		if err := svc.Ready(ctx); err != nil {
			return c.JSON(http.StatusServiceUnavailable, map[string]any{"error": map[string]string{"code": "not_ready", "message": "Database is not ready"}})
		}
		return c.JSON(http.StatusOK, map[string]string{"status": "ready"})
	})
	e.GET("/*", h.frontend)
	return e
}

func (h *Handler) upload(c echo.Context) error {
	req := c.Request()
	req.Body = http.MaxBytesReader(c.Response(), req.Body, MaxUploadBytes)
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		return &service.InputError{Message: "expected multipart/form-data with one CSV file named file (maximum request size 16 MiB)"}
	}
	if req.MultipartForm != nil {
		defer req.MultipartForm.RemoveAll()
	}
	if req.MultipartForm == nil || len(req.MultipartForm.File["file"]) != 1 {
		return &service.InputError{Message: "exactly one CSV file named file is required"}
	}
	file, err := req.MultipartForm.File["file"][0].Open()
	if err != nil {
		return err
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(req.Context(), 30*time.Second)
	defer cancel()
	result, err := h.service.Upload(ctx, file)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, result)
}

func (h *Handler) calculate(c echo.Context) error {
	ctx, cancel := context.WithTimeout(c.Request().Context(), 30*time.Second)
	defer cancel()
	items, err := h.service.Calculate(ctx, c.QueryParam("week"))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]any{"week": c.QueryParam("week"), "payout_count": len(items), "payouts": items})
}

func parsePage(value string, fallback int) (int, error) {
	if value == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, &service.InputError{Message: "page and page_size must be integers"}
	}
	return n, nil
}

func (h *Handler) list(c echo.Context) error {
	page, err := parsePage(c.QueryParam("page"), 1)
	if err != nil {
		return err
	}
	size, err := parsePage(c.QueryParam("page_size"), 20)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()
	result, err := h.service.List(ctx, c.QueryParam("week"), page, size)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, result)
}

func (h *Handler) transition(action string) echo.HandlerFunc {
	return func(c echo.Context) error {
		key := ""
		if action == "send" {
			key = c.Request().Header.Get("Idempotency-Key")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		result, replay, err := h.service.Transition(ctx, c.Param("id"), action, key)
		if err != nil {
			return err
		}
		if replay {
			c.Response().Header().Set("Idempotency-Replayed", "true")
		}
		return c.JSON(http.StatusOK, result)
	}
}

func (h *Handler) frontend(c echo.Context) error {
	path := c.Request().URL.Path
	for _, prefix := range []string{"/api", "/payouts", "/shipments", "/health"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return echo.ErrNotFound
		}
	}
	if h.staticDir == "" {
		return echo.ErrNotFound
	}
	clean := filepath.Clean("/" + path)
	filePath := filepath.Join(h.staticDir, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	info, err := os.Stat(filePath)
	if err == nil && !info.IsDir() {
		return c.File(filePath)
	}
	if filepath.Ext(path) != "" {
		return echo.ErrNotFound
	}
	index := filepath.Join(h.staticDir, "index.html")
	if _, err = os.Stat(index); err != nil {
		return echo.ErrNotFound
	}
	c.Response().Header().Set("Cache-Control", "no-cache")
	return c.File(index)
}

func (h *Handler) handleError(err error, c echo.Context) {
	if c.Response().Committed {
		return
	}
	status, code, message := http.StatusInternalServerError, "internal_error", "An unexpected server error occurred"
	var input *service.InputError
	var httpErr *echo.HTTPError
	switch {
	case errors.As(err, &input):
		status, code, message = http.StatusBadRequest, "invalid_input", input.Message
	case errors.Is(err, domain.ErrNotFound):
		status, code, message = http.StatusNotFound, "not_found", "Payout not found"
	case errors.Is(err, domain.ErrKeyConflict):
		status, code, message = http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used for a different payout"
	case errors.Is(err, domain.ErrStalePayout):
		status, code, message = http.StatusConflict, "stale_payout", "Shipments changed after calculation. Recalculate this week before approving the payout."
	case errors.Is(err, domain.ErrInvalidTransition):
		status, code, message = http.StatusConflict, "invalid_transition", "Only DRAFT -> APPROVED -> SENT is allowed; repeated transitions are conflicts"
	case errors.As(err, &httpErr):
		status = httpErr.Code
		code = "http_error"
		message = http.StatusText(status)
		if status == http.StatusRequestEntityTooLarge {
			status, code, message = http.StatusBadRequest, "invalid_input", "Request exceeds the 16 MiB limit"
		}
		if status >= 500 {
			status, code, message = http.StatusInternalServerError, "internal_error", "An unexpected server error occurred"
		}
	}
	if status >= 500 {
		h.logger.Error("request_failed", "error", err, "request_id", c.Response().Header().Get(echo.HeaderXRequestID))
	}
	if writeErr := c.JSON(status, map[string]any{"error": map[string]string{"code": code, "message": message}}); writeErr != nil {
		h.logger.Error("response_write_failed", "error", writeErr)
	}
}
