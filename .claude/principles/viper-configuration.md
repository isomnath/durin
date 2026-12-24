# Configuration management with Viper

## One config package with typed getters

All configuration reads go through the `config` package. No other package calls `viper.Get*`. This gives one place for every key and makes configuration testable.

The keys are flat `UPPER_SNAKE` names in `config.yaml`. `viper.AutomaticEnv()` lets an environment variable of the same name override a key. The file itself is optional, because in the cluster every key comes from the environment.

Each area has its own loader and its own struct: `LoadBaseConfig`, `LoadGatewayConfig`, `LoadModelRouterConfig` and `LoadOrchestrationConfig`. `LoadBaseConfig` runs first, because it sets viper up. A loader reads each key through a helper that marks the key as required or optional.

```go
func getString(key string, required bool) string {
    if required {
        checkKey(key)
    }
    return viper.GetString(key)
}

// checkKey fails fast at boot when a required key is in neither config.yaml nor the environment.
func checkKey(key string) {
    if !viper.IsSet(key) {
        log.Panicf("Missing key: %s", key)
    }
}
```

The rest of the code reads values through typed getters. The base keys have package functions, and each area exposes its struct with one method per key, for example `config.Gateway().PolicyFile()`.

```go
func GetAppAPIPort() int {
    return baseConfig.apiPort
}
```

## Rules

1. A key name is a constant in the `config` package, declared once.
2. A missing required key panics at boot, so the binary fails fast.
3. An optional key has a documented default.
4. A secret is never a config key. Secrets live in the secrets file, which the `secrets` package reads.
5. A new key is added to `config.sample.yaml` with a comment that says what it does.
