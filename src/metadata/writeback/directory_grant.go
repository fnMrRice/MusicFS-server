package writeback

import "os"

// CheckWriteAccess 核验本地文件插件此刻授予的写目录，与宿主配置的写回字段权限共同生效。
func (r Root) CheckWriteAccess() error {
	if r.OpenWritable == nil {
		return nil
	}
	dir, err := r.OpenWritable()
	if err != nil {
		return err
	}
	return dir.Close()
}

type guardedDisk struct {
	disk
	root Root
}

func openWritableDisk(root Root, target Target) (disk, error) {
	if err := root.CheckWriteAccess(); err != nil {
		return nil, err
	}
	d, err := openDisk(root, target)
	if err != nil || root.OpenWritable == nil {
		return d, err
	}
	return guardedDisk{disk: d, root: root}, nil
}

func (d guardedDisk) Create(name string, source *os.File) (*os.File, error) {
	if err := d.root.CheckWriteAccess(); err != nil {
		return nil, err
	}
	return d.disk.Create(name, source)
}

func (d guardedDisk) Rename(file *os.File, name string) error {
	if err := d.root.CheckWriteAccess(); err != nil {
		return err
	}
	return d.disk.Rename(file, name)
}

func (d guardedDisk) Discard(file *os.File) error {
	if err := d.root.CheckWriteAccess(); err != nil {
		return err
	}
	return d.disk.Discard(file)
}
