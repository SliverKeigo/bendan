package utils

import (
	"encoding/json"
	"log"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
)

var (
	configFileOnce sync.Once
	configFileData map[string]string
)

func loadConfigFile() map[string]string {
	configFileOnce.Do(func() {
		file, err := os.ReadFile(".config")
		if err != nil {
			return
		}
		rawMap := map[string]json.RawMessage{}
		if err = json.Unmarshal(file, &rawMap); err != nil {
			log.Printf("parse .config: %v", err)
			return
		}
		parsed := make(map[string]string, len(rawMap))
		for k, raw := range rawMap {
			var s string
			if json.Unmarshal(raw, &s) == nil {
				parsed[k] = s
			} else {
				parsed[k] = string(raw)
			}
		}
		configFileData = parsed
	})
	return configFileData
}

// Config reads an environment variable first, then a cached local .config JSON file.
func Config(name string) string {
	if value := os.Getenv(strings.ToUpper(name)); value != "" {
		return value
	}
	return loadConfigFile()[name]
}

const letterBytes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func RandString(n int) string {
	if n <= 0 {
		return ""
	}
	result := make([]byte, n)
	for i := range result {
		result[i] = letterBytes[rand.IntN(len(letterBytes))]
	}
	return string(result)
}
