// Package web embeds the frontend and the agent install script.
package web

import (
	"embed"
	_ "embed"
)

//go:embed static
var FS embed.FS

//go:embed install.sh
var InstallScript []byte
