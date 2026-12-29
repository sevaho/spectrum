package config

import (
	"log"

	"github.com/kelseyhightower/envconfig"
)

type Config struct {
	RELEASE           string `default:"0.0.1"`
	LOG_LEVEL         string `default:"info"` // debug, info, warn, error
	DATA_DIR          string `default:"data"`
	REPLAY_DOMAIN     string `default:"localhost"` // sites replay on <slug>.<REPLAY_DOMAIN>
	REPLAY_SCHEME     string `default:"http"`
	CHROME_PATH       string // empty: chromedp finds chromium/chrome on PATH
	CHROME_NO_SANDBOX bool   `default:"false"`
	SAVE_PAGES        int    `default:"40"` // pages crawled per site saved from the board
	SAVE_PARALLEL     int    `default:"2"`  // sites saved at once from the board
}

func New() *Config {

	config := Config{}

	// parse env vars to struct
	err := envconfig.Process("", &config)
	if err != nil {
		log.Fatalf("Failed to decode env vars to struct config/config.go: %s", err)
	}

	return &config
}
