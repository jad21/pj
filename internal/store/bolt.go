package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jad21/pj/internal/model"
	"go.etcd.io/bbolt"
)

var (
	ErrNotFound   = errors.New("proyecto no encontrado")
	ErrNameExists = errors.New("el nombre del proyecto ya existe")
	ErrPathExists = errors.New("la ruta del proyecto ya existe")
)

var (
	projectsBucket = []byte("projects")
	pathsBucket    = []byte("paths")
)

type BoltStore struct {
	db *bbolt.DB
}

func OpenDefault() (*BoltStore, error) {
	return openDefault(false)
}

func OpenDefaultReadOnly() (*BoltStore, error) {
	return openDefault(true)
}

func openDefault(readOnly bool) (*BoltStore, error) {
	dbPath, err := defaultDBPath()
	if err != nil {
		return nil, err
	}

	if readOnly {
		if _, err := os.Stat(dbPath); err != nil {
			return nil, err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create data dir: %w", err)
		}
	}

	db, err := bbolt.Open(dbPath, 0o600, &bbolt.Options{
		Timeout:  8 * time.Second,
		ReadOnly: readOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	if readOnly {
		return &BoltStore{db: db}, nil
	}

	if err := db.Update(func(tx *bbolt.Tx) error {
		if _, e := tx.CreateBucketIfNotExists(projectsBucket); e != nil {
			return e
		}
		if _, e := tx.CreateBucketIfNotExists(pathsBucket); e != nil {
			return e
		}
		return nil
	}); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init buckets: %w", err)
	}

	return &BoltStore{db: db}, nil
}

func (s *BoltStore) Close() error {
	return s.db.Close()
}

func (s *BoltStore) Add(p model.Project) error {
	if p.Name == "" {
		return fmt.Errorf("el nombre es obligatorio")
	}
	if p.Path == "" {
		return fmt.Errorf("la ruta es obligatoria")
	}

	return s.db.Update(func(tx *bbolt.Tx) error {
		projects := tx.Bucket(projectsBucket)
		paths := tx.Bucket(pathsBucket)

		if existingName := paths.Get([]byte(p.Path)); existingName != nil && string(existingName) != p.Name {
			return fmt.Errorf("%w: %s", ErrPathExists, string(existingName))
		}

		if existingRaw := projects.Get([]byte(p.Name)); existingRaw != nil {
			var existing model.Project
			if err := json.Unmarshal(existingRaw, &existing); err != nil {
				return err
			}
			if existing.Path != p.Path {
				return fmt.Errorf("%w: %s", ErrNameExists, p.Name)
			}
		}

		payload, err := json.Marshal(p)
		if err != nil {
			return err
		}

		if err := projects.Put([]byte(p.Name), payload); err != nil {
			return err
		}
		if err := paths.Put([]byte(p.Path), []byte(p.Name)); err != nil {
			return err
		}

		return nil
	})
}

func (s *BoltStore) GetByName(name string) (model.Project, error) {
	var project model.Project
	err := s.db.View(func(tx *bbolt.Tx) error {
		projects := tx.Bucket(projectsBucket)
		raw := projects.Get([]byte(name))
		if raw == nil {
			return ErrNotFound
		}
		return json.Unmarshal(raw, &project)
	})
	if err != nil {
		return model.Project{}, err
	}
	return project, nil
}

func (s *BoltStore) GetByPath(path string) (model.Project, error) {
	var project model.Project
	err := s.db.View(func(tx *bbolt.Tx) error {
		paths := tx.Bucket(pathsBucket)
		projects := tx.Bucket(projectsBucket)

		name := paths.Get([]byte(path))
		if name == nil {
			return ErrNotFound
		}

		raw := projects.Get(name)
		if raw == nil {
			return ErrNotFound
		}

		return json.Unmarshal(raw, &project)
	})
	if err != nil {
		return model.Project{}, err
	}
	return project, nil
}

func (s *BoltStore) List() ([]model.Project, error) {
	projects := make([]model.Project, 0)
	err := s.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket(projectsBucket)
		return bucket.ForEach(func(_, v []byte) error {
			var p model.Project
			if err := json.Unmarshal(v, &p); err != nil {
				return err
			}
			projects = append(projects, p)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return projects, nil
}

func (s *BoltStore) DeleteByName(name string) (bool, error) {
	deleted := false
	err := s.db.Update(func(tx *bbolt.Tx) error {
		projects := tx.Bucket(projectsBucket)
		paths := tx.Bucket(pathsBucket)

		raw := projects.Get([]byte(name))
		if raw == nil {
			return nil
		}

		var p model.Project
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}

		if err := projects.Delete([]byte(name)); err != nil {
			return err
		}
		if err := paths.Delete([]byte(p.Path)); err != nil {
			return err
		}

		deleted = true
		return nil
	})
	return deleted, err
}

func (s *BoltStore) DeleteByPath(path string) (bool, error) {
	deleted := false
	err := s.db.Update(func(tx *bbolt.Tx) error {
		projects := tx.Bucket(projectsBucket)
		paths := tx.Bucket(pathsBucket)

		name := paths.Get([]byte(path))
		if name == nil {
			return nil
		}

		if err := paths.Delete([]byte(path)); err != nil {
			return err
		}
		if err := projects.Delete(name); err != nil {
			return err
		}

		deleted = true
		return nil
	})
	return deleted, err
}

func (s *BoltStore) Rename(oldName, newName string) error {
	if oldName == "" || newName == "" {
		return fmt.Errorf("los nombres anterior y nuevo son obligatorios")
	}

	return s.db.Update(func(tx *bbolt.Tx) error {
		projects := tx.Bucket(projectsBucket)
		paths := tx.Bucket(pathsBucket)

		raw := projects.Get([]byte(oldName))
		if raw == nil {
			return ErrNotFound
		}
		if projects.Get([]byte(newName)) != nil {
			return fmt.Errorf("%w: %s", ErrNameExists, newName)
		}

		var p model.Project
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}

		p.Name = newName
		payload, err := json.Marshal(p)
		if err != nil {
			return err
		}

		if err := projects.Put([]byte(newName), payload); err != nil {
			return err
		}
		if err := projects.Delete([]byte(oldName)); err != nil {
			return err
		}
		if err := paths.Put([]byte(p.Path), []byte(newName)); err != nil {
			return err
		}

		return nil
	})
}

func defaultDBPath() (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "pj", "projects.db"), nil
}
