// Package web встраивает интерфейс в исполняемый файл сервера.
package web

import "embed"

// Files позволяет запускать собранный сервер из любой рабочей папки.
//
//go:embed *.html static/*
var Files embed.FS
