package web

import (
	"github.com/jusoaresg/gorgon/internal/history"
	"github.com/jusoaresg/gorgon/internal/history/service"
)

type Handler struct {
	Service *service.HistoryService
}

func NewHandler(deps *history.Dependencies) *Handler {
	return &Handler{
		Service: deps.Service,
	}
}
