// Package web 承载内嵌的前端静态资源，编译进单二进制。
package web

import "embed"

//go:embed static
var Assets embed.FS
