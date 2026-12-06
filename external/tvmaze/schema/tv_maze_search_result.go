package schema

import (
	"github.com/jusoaresg/gorgon/pkg/schemas/dtos"
)

type SearchResult struct {
	Show    dtos.ShowDto
	IsAdded bool
	// LibraryID is the local show ID when IsAdded is true (0 otherwise).
	LibraryID int64
}
