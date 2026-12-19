package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"lumistem/compiler-services/internal/arduino"
	"lumistem/compiler-services/internal/config"
	"lumistem/compiler-services/internal/logs"
)

var requiredCores = []struct {
	ID    string
	Label string
}{
	{ID: "arduino:avr", Label: "board Arduino AVR"},
	{ID: "esp32:esp32", Label: "board ESP32"},
}

// bootstrapArduino ensures arduino-cli, its config file and the board cores
// required for Arduino and ESP32 are installed. It returns the components
// that were downloaded during this run.
func bootstrapArduino(ctx context.Context, cfg *config.Config, onStatus func(string)) ([]string, error) {
	status := func(text string) {
		if onStatus != nil {
			onStatus(text)
		}
	}

	var installed []string

	status("Đang kiểm tra arduino-cli...")
	cliPresent := false
	if _, err := exec.LookPath(cfg.ArduinoCLIPath); err == nil {
		cliPresent = true
	}
	if !cliPresent {
		status("Đang tải arduino-cli...")
	}
	if err := arduino.InstallCLI(ctx, cfg.ArduinoCLIPath); err != nil {
		return installed, fmt.Errorf("cài đặt arduino-cli: %w", err)
	}
	if !cliPresent {
		installed = append(installed, "arduino-cli")
	}

	if err := ensureArduinoConfig(cfg); err != nil {
		return installed, err
	}

	var missing []string
	cfg.ArduinoMu.RLock()
	for _, core := range requiredCores {
		ok, err := arduino.IsCoreInstalled(ctx, cfg.ArduinoCLIPath, cfg.ArduinoConfigFile, core.ID)
		if err != nil {
			logs.Error("Check core %s: %v", core.ID, err)
		}
		if !ok {
			missing = append(missing, core.ID)
		}
	}
	cfg.ArduinoMu.RUnlock()
	if len(missing) == 0 {
		return installed, nil
	}

	cfg.ArduinoMu.Lock()
	defer cfg.ArduinoMu.Unlock()

	status("Cập nhật danh sách board...")
	for _, args := range [][]string{{"core", "update-index"}, {"lib", "update-index"}} {
		if _, err := arduino.Command(ctx, cfg.ArduinoCLIPath, cfg.ArduinoConfigFile, args...); err != nil {
			logs.Error("Update indexes (%s): %v", strings.Join(args, " "), err)
		}
	}

	var errs []error
	for _, core := range requiredCores {
		if !slices.Contains(missing, core.ID) {
			continue
		}
		status("Đang tải " + core.Label + "...")
		if _, err := arduino.InstallCore(ctx, cfg.ArduinoCLIPath, cfg.ArduinoConfigFile, core.ID, nil); err != nil {
			logs.Error("Install core %s: %v", core.ID, err)
			errs = append(errs, fmt.Errorf("%s: %w", core.ID, err))
			continue
		}
		installed = append(installed, core.Label)
	}
	if len(errs) > 0 {
		return installed, fmt.Errorf("cài đặt board: %w", errors.Join(errs...))
	}

	return installed, nil
}

func ensureArduinoConfig(cfg *config.Config) error {
	if _, err := os.Stat(cfg.ArduinoConfigFile); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("kiểm tra cấu hình Arduino: %w", err)
	}

	stagingDir := filepath.Join(cfg.ArduinoDataDir, "staging")
	userDir := filepath.Join(cfg.ArduinoDataDir, "user")
	for _, dir := range []string{cfg.ArduinoDataDir, stagingDir, userDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("tạo thư mục Arduino: %w", err)
		}
	}

	contents := fmt.Appendf(nil, `directories:
  data: %s
  downloads: %s
  user: %s
board_manager:
  additional_urls:
    - https://espressif.github.io/arduino-esp32/package_esp32_index.json
library:
  enable_unsafe_install: true
`, cfg.ArduinoDataDir, stagingDir, userDir)
	if err := os.WriteFile(cfg.ArduinoConfigFile, contents, 0o600); err != nil {
		return fmt.Errorf("ghi cấu hình Arduino: %w", err)
	}
	return nil
}
