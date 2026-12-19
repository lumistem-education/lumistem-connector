package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"lumistem/compiler-services/internal/arduino"
	"lumistem/compiler-services/internal/config"
	"lumistem/compiler-services/internal/model"
)

func NewListLibrariesHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg.ArduinoMu.RLock()
		defer cfg.ArduinoMu.RUnlock()
		raw, err := arduino.ListLibraries(r.Context(), cfg.ArduinoCLIPath, cfg.ArduinoConfigFile)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "list libraries: " + err.Error()})
			return
		}

		var parsed struct {
			InstalledLibraries []struct {
				Library struct {
					Name    string `json:"name"`
					Version string `json:"version"`
					Author  string `json:"author"`
				} `json:"library"`
			} `json:"installed_libraries"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "invalid library list"})
			return
		}

		result := make([]model.LibraryInfo, 0, len(parsed.InstalledLibraries))
		for _, entry := range parsed.InstalledLibraries {
			result = append(result, model.LibraryInfo{
				Name:    entry.Library.Name,
				Version: entry.Library.Version,
				Author:  entry.Library.Author,
			})
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}
}

func NewInstallLibraryHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req model.InstallLibraryRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !arduino.ValidLibrary(req.Name) || !arduino.ValidVersion(req.Version) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "invalid request"})
			return
		}

		cfg.ArduinoMu.Lock()
		defer cfg.ArduinoMu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), cfg.LibraryOpTimeout)
		defer cancel()

		if _, err := arduino.InstallLibrary(ctx, cfg.ArduinoCLIPath, cfg.ArduinoConfigFile, req.Name, req.Version, nil); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "install library: " + err.Error()})
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(model.SuccessResponse{Message: "library installed"})
	}
}

func NewInstallLibraryZipHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req model.InstallLibraryZipRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "invalid zip path"})
			return
		}
		zipPath := normalizeZipPath(req.Path)
		if !arduino.ValidZipPath(zipPath) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "invalid zip path"})
			return
		}
		if !filepath.IsAbs(zipPath) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "zip path must be absolute"})
			return
		}
		zipPath = filepath.Clean(zipPath)
		info, err := os.Stat(zipPath)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			if os.IsNotExist(err) {
				_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "zip file not found"})
			} else {
				_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "cannot access zip file: " + err.Error()})
			}
			return
		}
		if !info.Mode().IsRegular() {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "zip path is not a file"})
			return
		}
		file, err := os.Open(zipPath)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "cannot read zip file: " + err.Error()})
			return
		}
		file.Close()

		cfg.ArduinoMu.Lock()
		defer cfg.ArduinoMu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), cfg.LibraryOpTimeout)
		defer cancel()

		if _, err := arduino.InstallLibraryZip(ctx, cfg.ArduinoCLIPath, cfg.ArduinoConfigFile, zipPath, nil); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "install library: " + err.Error()})
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(model.SuccessResponse{Message: "library installed"})
	}
}

func normalizeZipPath(raw string) string {
	path := strings.TrimSpace(raw)
	if len(path) >= 2 {
		first, last := path[0], path[len(path)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			path = strings.TrimSpace(path[1 : len(path)-1])
		}
	}
	return expandHomePath(path)
}

func expandHomePath(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, `~\`) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == "~" {
		return home
	}
	return filepath.Join(home, path[2:])
}

func NewUninstallLibraryHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !arduino.ValidLibrary(name) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "invalid request"})
			return
		}

		cfg.ArduinoMu.Lock()
		defer cfg.ArduinoMu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), cfg.LibraryOpTimeout)
		defer cancel()

		if _, err := arduino.UninstallLibrary(ctx, cfg.ArduinoCLIPath, cfg.ArduinoConfigFile, name, nil); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(model.ErrorResponse{Error: "uninstall library: " + err.Error()})
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(model.SuccessResponse{Message: "library uninstalled"})
	}
}
