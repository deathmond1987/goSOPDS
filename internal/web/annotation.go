package web

import (
	"gosopds/internal/covers"
	"gosopds/internal/store"
)

func (s *Server) readBookSource(b store.Book) ([]byte, error) {
	return covers.ReadSource(b, s.cfg.RootLib)
}

func (s *Server) ensureAnnotations(books []store.Book) {
	covers.EnsureAnnotations(s.st, s.cfg.RootLib, books)
}
