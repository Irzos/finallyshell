//go:build !darwin && !windows

package filedrag

import "errors"

const Available = false
const NeedsDeferredStart = false

func Start(_ uintptr, _ Source) error { return errors.ErrUnsupported }
