//go:build !linux || android || nogpu

package tabproc

func Spawn(o SpawnOptions) (*Proc, error) { return nil, ErrUnsupported }
