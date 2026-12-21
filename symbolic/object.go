// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symbolic

import (
	"debug/dwarf"
	"io"
	"path/filepath"
	"strings"

	"github.com/cafecito-games/observe/symbolic/debugid"
	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/elfdwarf"
	"github.com/cafecito-games/observe/symbolic/machodwarf"
	"github.com/cafecito-games/observe/symbolic/pedwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

// Object represents a validated Mach-O, ELF or PE debug object ready for
// symcache construction via dwarfbuild.Build.
type Object struct {
	DebugID       string
	DebugIDBytes  [debugid.ByteLen]byte
	CodeID        string
	Arch          symcache.Arch
	ObjectKind    symcache.ObjectKind
	ObjectName    string
	ImageBase     uint64
	OriginalPath  string
	BundlePath    string
	CompanionPath string
	DWARF         *dwarf.Data

	closer io.Closer
}

// Close releases the underlying file handle associated with this object.
func (o *Object) Close() error {
	if o == nil || o.closer == nil {
		return nil
	}
	closer := o.closer
	o.closer = nil
	return closer.Close()
}

// BuildOptions returns dwarfbuild.Options populated from this object's metadata.
func (o *Object) BuildOptions() dwarfbuild.Options {
	return dwarfbuild.Options{
		DebugID:    o.DebugIDBytes,
		Arch:       o.Arch,
		ObjectKind: o.ObjectKind,
		ImageBase:  o.ImageBase,
	}
}

func fromMachO(obj *machodwarf.Object) *Object {
	return &Object{
		DebugID:      obj.DebugID,
		DebugIDBytes: obj.DebugIDBytes,
		CodeID:       obj.CodeID,
		Arch:         obj.Arch,
		ObjectKind:   obj.ObjectKind,
		ObjectName:   obj.ObjectName,
		ImageBase:    obj.ImageBase,
		OriginalPath: obj.OriginalPath,
		BundlePath:   obj.BundlePath,
		DWARF:        obj.DWARF,
		closer:       obj,
	}
}

func fromELF(obj *elfdwarf.Object) *Object {
	return &Object{
		DebugID:       obj.DebugID,
		DebugIDBytes:  obj.DebugIDBytes,
		CodeID:        obj.CodeID,
		Arch:          obj.Arch,
		ObjectKind:    obj.ObjectKind,
		ObjectName:    obj.ObjectName,
		ImageBase:     obj.ImageBase,
		OriginalPath:  obj.OriginalPath,
		CompanionPath: obj.CompanionPath,
		DWARF:         obj.DWARF,
		closer:        obj,
	}
}

func fromPE(obj *pedwarf.Object, target Target) *Object {
	return &Object{
		DebugID:       obj.DebugID,
		DebugIDBytes:  obj.DebugIDBytes,
		Arch:          symcache.ArchAMD64,
		ObjectKind:    symcache.ObjectKindPE,
		ObjectName:    strings.TrimSuffix(filepath.Base(target.Path), ".debug"),
		ImageBase:     obj.ImageBase,
		OriginalPath:  target.Path,
		CompanionPath: target.CompanionPath,
		DWARF:         obj.DWARF,
	}
}
