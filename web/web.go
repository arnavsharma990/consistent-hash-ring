// Package web embeds the RingScope dashboard assets so the server ships as
// a single binary.
package web

import "embed"

// Files holds the dashboard's static assets.
//
//go:embed index.html styles.css app.js favicon.svg
var Files embed.FS
