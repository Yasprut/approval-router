package adminhttp

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed ui/*
var uiContent embed.FS

func uiFiles() http.FileSystem {
	files, err := fs.Sub(uiContent, "ui")
	if err != nil {
		panic(err)
	}
	return http.FS(files)
}
