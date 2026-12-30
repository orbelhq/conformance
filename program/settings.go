package program

import (
	"context"
	"os"
)

// Settings are the environment variables of one start. An empty value takes the setting away.
type Settings map[string]string

// productionSettings gives what a production server needs, and nothing that is optional.
func (p Program) productionSettings(ctx context.Context, folder string) (Settings, error) {
	port, err := p.ports.take(ctx)
	if err != nil {
		return nil, err
	}

	metricsPort, err := p.ports.take(ctx)
	if err != nil {
		return nil, err
	}

	workerPort, err := p.ports.take(ctx)
	if err != nil {
		return nil, err
	}

	database, err := EmptySQLite(folder, "app.db")
	if err != nil {
		return nil, err
	}

	return Settings{
		"DATABASE_URL":        database,
		"METRICS_PORT":        metricsPort,
		"METRICS_WORKER_PORT": workerPort,
		"PORT":                port,
		"REQUESTS_PER_MINUTE": "1000000",
		"TRUSTED_PROXIES":     "none",
	}, nil
}

// environmentVariables keeps from this machine only what a language needs to run.
func environmentVariables(settings Settings) []string {
	all := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}

	for name, value := range settings {
		if value != "" {
			all = append(all, name+"="+value)
		}
	}

	return all
}
