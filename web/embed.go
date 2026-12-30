// Package web embeds the production assets built by Vite from web/.
package web

import "embed"

// Dist contains index.html, hashed UI assets under assets/, and hosted browser
// modules under vendor/. Run npm run build in web/ before compiling the Go binary.
//
//go:embed all:dist
var Dist embed.FS
