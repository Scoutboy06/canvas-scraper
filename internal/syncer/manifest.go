package syncer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const manifestVersion = 1

type Manifest struct {
	Version     int               `json:"version"`
	InstanceURL string            `json:"instance_url"`
	Assets      map[string]*Asset `json:"assets"`
	path        string
}

type Asset struct {
	Kind        string `json:"kind"`
	CourseID    int64  `json:"course_id"`
	RemoteID    string `json:"remote_id"`
	Fingerprint string `json:"fingerprint,omitempty"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	Path        string `json:"path"`
}

func LoadManifest(path string) (*Manifest, error) {
	m := &Manifest{Version: manifestVersion, Assets: make(map[string]*Asset), path: path}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return m, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read sync manifest: %w", err)
	}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("decode sync manifest: %w", err)
	}
	if m.Version != manifestVersion {
		return nil, fmt.Errorf("unsupported manifest version %d", m.Version)
	}
	if m.Assets == nil {
		m.Assets = make(map[string]*Asset)
	}
	m.path = path
	return m, nil
}

func (m *Manifest) Save() error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return fmt.Errorf("create manifest directory: %w", err)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("encode sync manifest: %w", err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(m.path), ".manifest-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary manifest: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write sync manifest: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close sync manifest: %w", err)
	}
	if err := os.Rename(tmpName, m.path); err != nil {
		return fmt.Errorf("replace sync manifest: %w", err)
	}
	return nil
}
