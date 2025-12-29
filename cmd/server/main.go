package main

import (
	"tourgor/internal/app"
	"tourgor/internal/config"
)

func main() {
	cfg := config.MustLoad()
	app.Run(cfg)
}
