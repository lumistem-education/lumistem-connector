package logs

import (
	"io"
	"log"
	"os"
	"path/filepath"
)

var logger = log.New(os.Stderr, "", log.LstdFlags|log.LUTC)

func EnableFile(path string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	logger.SetOutput(io.MultiWriter(file, os.Stderr))
	return nil
}

func Info(format string, args ...any) {
	logger.Printf("INFO "+format, args...)
}

func Error(format string, args ...any) {
	logger.Printf("ERROR "+format, args...)
}

func Fatal(format string, args ...any) {
	logger.Fatalf("FATAL "+format, args...)
}
