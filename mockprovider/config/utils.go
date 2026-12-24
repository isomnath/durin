package config

import (
	"log"

	"github.com/spf13/viper"
)

func getString(key string, required bool) string {
	if required {
		checkKey(key)
	}
	return viper.GetString(key)
}

func getInt(key string, required bool) int {
	if required {
		checkKey(key)
	}
	return viper.GetInt(key)
}

// checkKey fails fast at boot when a required key is in neither config.yaml nor the environment.
// It names the key, never a value.
func checkKey(key string) {
	if !viper.IsSet(key) {
		log.Panicf("Missing key: %s", key)
	}
}
