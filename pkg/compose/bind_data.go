package compose

import (
	"fmt"
	"os"
	"path/filepath"
)

func StageBindData(stackName string, mounts map[string]Mount) error {
	return stageBindData(filepath.Join("/floatlab", stackName), mounts)
}

func stageBindData(project string, mounts map[string]Mount) error {
	root, err := os.OpenRoot(project)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	for _, mount := range mounts {
		if mount.Type != "bind" {
			continue
		}
		source := filepath.Clean(mount.Source)
		staged := ".floatlab-import-" + filepath.Base(mount.Dataset)
		if _, err := root.Lstat(staged); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		info, err := root.Lstat(source)
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("managed bind source %s must be a directory", mount.Source)
		}
		if err := root.Rename(source, staged); err != nil {
			return fmt.Errorf("stage bind data %s: %w", mount.Source, err)
		}
	}
	return nil
}

func RestoreBindData(stackName string, mounts map[string]Mount) error {
	root := filepath.Join("/floatlab", stackName)
	for _, mount := range mounts {
		if mount.Type != "bind" {
			continue
		}
		target := filepath.Join(root, filepath.Base(mount.Dataset))
		staged := filepath.Join(root, ".floatlab-import-"+filepath.Base(mount.Dataset))
		info, err := os.Lstat(staged)
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("staged bind source %s must be a directory", staged)
		}
		if info, err = os.Lstat(target); err != nil {
			return err
		} else if !info.IsDir() {
			return fmt.Errorf("managed bind target %s must be a directory", target)
		}
		if err := CopyProject(staged, target); err != nil {
			return fmt.Errorf("import bind data %s: %w", mount.Source, err)
		}
		if err := os.RemoveAll(staged); err != nil {
			return err
		}
	}
	return nil
}

// RestoreUncreatedBindData puts staged files back if the destination dataset was not created.
func RestoreUncreatedBindData(stackName string, mount Mount) error {
	return restoreUncreatedBindData(filepath.Join("/floatlab", stackName), mount)
}

func restoreUncreatedBindData(project string, mount Mount) error {
	root, err := os.OpenRoot(project)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	defer root.Close()
	target := filepath.Base(mount.Dataset)
	staged := ".floatlab-import-" + target
	if _, err := root.Lstat(staged); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	source := filepath.Clean(mount.Source)
	if _, err := root.Lstat(target); !os.IsNotExist(err) {
		return fmt.Errorf("bind data for %s is preserved in %s", mount.Source, filepath.Join(root.Name(), staged))
	}
	if _, err := root.Lstat(source); !os.IsNotExist(err) {
		return fmt.Errorf("bind data for %s is preserved in %s", mount.Source, filepath.Join(root.Name(), staged))
	}
	return root.Rename(staged, source)
}
