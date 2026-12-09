// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dwarfbuild

import (
	"bytes"
	"debug/dwarf"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cafecito-games/observe/symbolic/demangle"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

// attrMIPSLinkageName is the legacy DWARF 2/3 GNU extension attribute for mangled linkage names.
const attrMIPSLinkageName = dwarf.Attr(0x2007)

// maxOriginChainDepth bounds abstract_origin / specification traversal to prevent infinite loops on cyclic DWARF.
const maxOriginChainDepth = 16

// Options configures a DWARF-to-symcache build.
type Options struct {
	// DebugID is the 16-byte content identifier of the source debug object.
	DebugID [16]byte

	// Arch is the CPU architecture recorded in the symcache header.
	Arch symcache.Arch

	// ObjectKind is the binary container format recorded in the symcache header.
	ObjectKind symcache.ObjectKind

	// ImageBase is the preferred virtual base address of the object's loadable
	// image (such as __TEXT vmaddr on Mach-O or the lowest PT_LOAD vaddr on ELF).
	// DWARF addresses are converted to image-relative offsets by subtracting ImageBase.
	ImageBase uint64
}

// Result reports statistics and metadata collected during a DWARF build.
type Result struct {
	// UnitsProcessed is the count of compile units that contributed usable address ranges.
	UnitsProcessed int

	// UnitsSkipped is the count of compile units skipped due to DWARF read errors.
	UnitsSkipped int

	// DroppedRecords is the count of functions or ranges omitted (for example,
	// rangeless concrete functions or addresses outside the uint32 image range).
	DroppedRecords int

	// CompDirs contains the deduplicated, deterministically sorted DW_AT_comp_dir
	// paths declared by compile units in the debug object.
	CompDirs []string

	// BytesWritten is the number of symcache bytes written to output by BuildTo.
	BytesWritten int64
}

// Build reads DWARF debug information one compile unit at a time and returns a
// deterministic, inline-aware symcache byte slice along with build statistics.
// On failure, Build returns a nil byte slice and a typed error.
func Build(data *dwarf.Data, opts Options) ([]byte, Result, error) {
	var buffer bytes.Buffer
	result, err := BuildTo(&buffer, data, opts)
	if err != nil {
		return nil, result, err
	}
	return buffer.Bytes(), result, nil
}

// BuildTo reads DWARF debug information one compile unit at a time and writes a
// deterministic, inline-aware symcache to output. On any failure (including zero
// usable units), nothing is written to output.
func BuildTo(output io.Writer, data *dwarf.Data, opts Options) (Result, error) {
	var result Result
	if output == nil {
		return result, ErrNilOutput
	}
	if data == nil {
		return result, ErrNilData
	}

	writer := symcache.NewWriter(opts.DebugID, opts.Arch, opts.ObjectKind)
	compDirSet := make(map[string]struct{})
	var allSpans []spanRecord
	var nextOrder uint32

	unitReader := data.Reader()
	var lastUnitErr error
	for {
		unitEntry, err := unitReader.Next()
		if err != nil {
			// When the final compile unit in .debug_info has a corrupt child DIE,
			// SkipChildren decodes those children and records the same error already
			// counted by processCompileUnit; avoid double-counting that unit.
			if lastUnitErr == nil || err.Error() != lastUnitErr.Error() {
				result.UnitsSkipped++
			}
			break
		}
		if unitEntry == nil {
			break
		}
		lastUnitErr = nil
		if unitEntry.Tag != dwarf.TagCompileUnit && unitEntry.Tag != dwarf.TagPartialUnit {
			if unitEntry.Children {
				unitReader.SkipChildren()
			}
			continue
		}

		unitOffset := unitEntry.Offset
		if unitEntry.Children {
			// Advance unitReader directly to the next compile unit without decoding
			// this unit's children, isolating child parse errors to this unit.
			unitReader.SkipChildren()
		}

		unitResult, unitErr := processCompileUnit(data, unitOffset, opts, writer, &nextOrder)
		if unitErr != nil {
			result.UnitsSkipped++
			lastUnitErr = unitErr
			continue
		}

		result.DroppedRecords += unitResult.droppedRecords
		if unitResult.compDir != "" {
			compDirSet[unitResult.compDir] = struct{}{}
		}
		if len(unitResult.spans) > 0 {
			result.UnitsProcessed++
			allSpans = append(allSpans, unitResult.spans...)
		}
	}

	if len(compDirSet) > 0 {
		result.CompDirs = make([]string, 0, len(compDirSet))
		for dir := range compDirSet {
			result.CompDirs = append(result.CompDirs, dir)
		}
		slices.Sort(result.CompDirs)
	}

	if result.UnitsProcessed == 0 || len(allSpans) == 0 {
		return result, fmt.Errorf("%w: processed=%d skipped=%d", ErrNoUsableUnits, result.UnitsProcessed, result.UnitsSkipped)
	}

	flatSpans := deoverlapSpans(allSpans)
	rangeInputs := coalesceToRangeInputs(flatSpans)
	if len(rangeInputs) == 0 {
		return result, fmt.Errorf("%w: all ranges collapsed", ErrNoUsableUnits)
	}

	for _, rangeInput := range rangeInputs {
		writer.AddRange(rangeInput)
	}

	written, err := writer.WriteTo(output)
	result.BytesWritten = written
	if err != nil {
		return result, err
	}
	return result, nil
}

type unitOutput struct {
	compDir        string
	spans          []spanRecord
	droppedRecords int
}

type dieNameInfo struct {
	linkageName    string
	qualifiedName  string
	abstractOrigin dwarf.Offset
	hasOrigin      bool
	specification  dwarf.Offset
	hasSpec        bool
}

type unitFunc struct {
	dieOffset    dwarf.Offset
	parentLocal  int
	callFilePath string
	callLine     uint32
	inlineDepth  uint16
}

type activeFuncFrame struct {
	depth        int
	dieOffset    dwarf.Offset
	localIndex   int
	parentLocal  int
	callFilePath string
	callLine     uint32
	inlineDepth  uint16
}

type activeScopeFrame struct {
	depth int
	name  string
}

func processCompileUnit(
	data *dwarf.Data,
	unitOffset dwarf.Offset,
	opts Options,
	writer *symcache.Writer,
	nextOrder *uint32,
) (unitOutput, error) {
	var out unitOutput

	reader := data.Reader()
	reader.Seek(unitOffset)
	unitEntry, err := reader.Next()
	if err != nil {
		return out, err
	}
	if unitEntry == nil {
		return out, io.ErrUnexpectedEOF
	}

	if compDir, ok := unitEntry.Val(dwarf.AttrCompDir).(string); ok && compDir != "" {
		out.compDir = sanitizeUTF8(compDir)
	}

	lineFiles, lineIntervals, err := readUnitLineTable(data, unitEntry, opts.ImageBase)
	if err != nil {
		return out, err
	}

	if !unitEntry.Children {
		return out, nil
	}

	unitDefs := make(map[dwarf.Offset]dieNameInfo)
	var funcs []unitFunc
	var spans []spanRecord
	var funcStack []activeFuncFrame
	var scopeStack []activeScopeFrame

	materializeFrame := func(stackIdx int) int {
		frame := &funcStack[stackIdx]
		if frame.localIndex >= 0 {
			return frame.localIndex
		}
		parentLocal := -1
		if frame.parentLocal >= 0 {
			parentLocal = frame.parentLocal
		} else if stackIdx > 0 && frame.inlineDepth > 0 {
			parentLocal = materializeStackParent(funcStack, stackIdx-1, &funcs)
		}
		frame.localIndex = len(funcs)
		funcs = append(funcs, unitFunc{
			dieOffset:    frame.dieOffset,
			parentLocal:  parentLocal,
			callFilePath: frame.callFilePath,
			callLine:     frame.callLine,
			inlineDepth:  frame.inlineDepth,
		})
		return frame.localIndex
	}

	depth := 1
	for depth > 0 {
		entry, nextErr := reader.Next()
		if nextErr != nil {
			return out, nextErr
		}
		if entry == nil {
			// Truncated compile unit missing terminating null sibling entry.
			return out, io.ErrUnexpectedEOF
		}

		if entry.Tag == 0 {
			for len(funcStack) > 0 && funcStack[len(funcStack)-1].depth == depth {
				funcStack = funcStack[:len(funcStack)-1]
			}
			for len(scopeStack) > 0 && scopeStack[len(scopeStack)-1].depth == depth {
				scopeStack = scopeStack[:len(scopeStack)-1]
			}
			depth--
			continue
		}

		switch entry.Tag {
		case dwarf.TagNamespace, dwarf.TagClassType, dwarf.TagStructType, dwarf.TagUnionType:
			if entry.Children {
				if scopeName, ok := entry.Val(dwarf.AttrName).(string); ok && scopeName != "" {
					scopeStack = append(scopeStack, activeScopeFrame{
						depth: depth + 1,
						name:  sanitizeUTF8(scopeName),
					})
				}
			}

		case dwarf.TagSubprogram:
			unitDefs[entry.Offset] = extractDIENameInfo(entry, scopeStack)

			rawRanges, rangeErr := data.Ranges(entry)
			if rangeErr != nil {
				return out, rangeErr
			}
			relRanges, dropped := convertRanges(rawRanges, opts.ImageBase)
			out.droppedRecords += dropped

			localIndex := -1
			if len(relRanges) > 0 {
				localIndex = len(funcs)
				funcs = append(funcs, unitFunc{
					dieOffset:   entry.Offset,
					parentLocal: -1,
					inlineDepth: 0,
				})
				for _, rng := range relRanges {
					*nextOrder++
					spans = append(spans, spanRecord{
						start:       rng[0],
						end:         rng[1],
						funcID:      uint32(localIndex),
						file:        symcache.NoFile,
						line:        0,
						inlineDepth: 0,
						origWidth:   rng[1] - rng[0],
						order:       *nextOrder,
					})
				}
			} else if !isDeclarationOrAbstract(entry) {
				out.droppedRecords++
			}

			if entry.Children {
				funcStack = append(funcStack, activeFuncFrame{
					depth:       depth + 1,
					dieOffset:   entry.Offset,
					localIndex:  localIndex,
					parentLocal: -1,
					inlineDepth: 0,
				})
			}

		case dwarf.TagInlinedSubroutine:
			unitDefs[entry.Offset] = extractDIENameInfo(entry, nil)

			rawRanges, rangeErr := data.Ranges(entry)
			if rangeErr != nil {
				return out, rangeErr
			}
			relRanges, dropped := convertRanges(rawRanges, opts.ImageBase)
			out.droppedRecords += dropped

			callFilePath := resolveCallFile(entry, lineFiles)
			callLine := resolveCallLine(entry)

			parentStackIdx := len(funcStack) - 1
			var inlineDepth uint16
			if parentStackIdx >= 0 {
				inlineDepth = funcStack[parentStackIdx].inlineDepth + 1
			}

			localIndex := -1
			parentLocal := -1
			if len(relRanges) > 0 {
				if parentStackIdx >= 0 {
					parentLocal = materializeFrame(parentStackIdx)
				}
				localIndex = len(funcs)
				funcs = append(funcs, unitFunc{
					dieOffset:    entry.Offset,
					parentLocal:  parentLocal,
					callFilePath: callFilePath,
					callLine:     callLine,
					inlineDepth:  inlineDepth,
				})
				for _, rng := range relRanges {
					*nextOrder++
					spans = append(spans, spanRecord{
						start:       rng[0],
						end:         rng[1],
						funcID:      uint32(localIndex),
						file:        symcache.NoFile,
						line:        0,
						inlineDepth: inlineDepth,
						origWidth:   rng[1] - rng[0],
						order:       *nextOrder,
					})
				}
			} else {
				out.droppedRecords++
			}

			if entry.Children {
				funcStack = append(funcStack, activeFuncFrame{
					depth:        depth + 1,
					dieOffset:    entry.Offset,
					localIndex:   localIndex,
					parentLocal:  parentLocal,
					callFilePath: callFilePath,
					callLine:     callLine,
					inlineDepth:  inlineDepth,
				})
			}
		}

		if entry.Children {
			depth++
		}
	}

	if len(spans) == 0 {
		return out, nil
	}

	var lookupReader *dwarf.Reader
	globalFuncIDs := make([]uint32, len(funcs))
	for index, fn := range funcs {
		rawName := resolveFunctionName(fn.dieOffset, unitDefs, data, &lookupReader)
		funcName := sanitizeUTF8(demangle.Demangle(rawName))

		parentGlobal := symcache.NoParent
		if fn.parentLocal >= 0 {
			parentGlobal = globalFuncIDs[fn.parentLocal]
		}
		callFileGlobal := symcache.NoFile
		if fn.callFilePath != "" {
			callFileGlobal = writer.AddFile(fn.callFilePath)
		}

		globalFuncIDs[index] = writer.AddFunc(symcache.FuncInput{
			Name:     funcName,
			Parent:   parentGlobal,
			CallFile: callFileGlobal,
			CallLine: fn.callLine,
		})
	}

	for index := range spans {
		spans[index].funcID = globalFuncIDs[spans[index].funcID]
	}

	flattened := deoverlapSpans(spans)
	out.spans = attachLineInfo(flattened, lineIntervals, writer.AddFile)
	return out, nil
}

func materializeStackParent(funcStack []activeFuncFrame, stackIdx int, funcs *[]unitFunc) int {
	frame := &funcStack[stackIdx]
	if frame.localIndex >= 0 {
		return frame.localIndex
	}
	parentLocal := -1
	if frame.parentLocal >= 0 {
		parentLocal = frame.parentLocal
	} else if stackIdx > 0 && frame.inlineDepth > 0 {
		parentLocal = materializeStackParent(funcStack, stackIdx-1, funcs)
	}
	frame.localIndex = len(*funcs)
	*funcs = append(*funcs, unitFunc{
		dieOffset:    frame.dieOffset,
		parentLocal:  parentLocal,
		callFilePath: frame.callFilePath,
		callLine:     frame.callLine,
		inlineDepth:  frame.inlineDepth,
	})
	return frame.localIndex
}

func readUnitLineTable(data *dwarf.Data, unitEntry *dwarf.Entry, imageBase uint64) ([]*dwarf.LineFile, []lineInterval, error) {
	lineReader, err := data.LineReader(unitEntry)
	if err != nil {
		return nil, nil, err
	}
	if lineReader == nil {
		return nil, nil, nil
	}

	files := lineReader.Files()
	var intervals []lineInterval
	var previous dwarf.LineEntry
	hasPrevious := false

	var current dwarf.LineEntry
	for {
		nextErr := lineReader.Next(&current)
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return nil, nil, nextErr
		}

		if hasPrevious && !previous.EndSequence && current.Address > previous.Address {
			if start, end, ok := toRelativeRange(previous.Address, current.Address, imageBase); ok {
				filePath := ""
				if previous.File != nil && previous.File.Name != "" {
					filePath = sanitizeUTF8(previous.File.Name)
				}
				var lineNum uint32
				if previous.Line > 0 && uint64(previous.Line) <= math.MaxUint32 {
					lineNum = uint32(previous.Line)
				}
				intervals = append(intervals, lineInterval{
					start: start,
					end:   end,
					file:  filePath,
					line:  lineNum,
				})
			}
		}

		previous = current
		hasPrevious = !current.EndSequence
	}

	return files, normalizeLineIntervals(intervals), nil
}

func extractDIENameInfo(entry *dwarf.Entry, scopeStack []activeScopeFrame) dieNameInfo {
	var info dieNameInfo
	if linkage, ok := entry.Val(dwarf.AttrLinkageName).(string); ok && linkage != "" {
		info.linkageName = linkage
	} else if mipsLinkage, ok := entry.Val(attrMIPSLinkageName).(string); ok && mipsLinkage != "" {
		info.linkageName = mipsLinkage
	}

	if name, ok := entry.Val(dwarf.AttrName).(string); ok && name != "" {
		info.qualifiedName = qualifyName(name, scopeStack)
	}

	if origin, ok := entry.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset); ok {
		info.abstractOrigin = origin
		info.hasOrigin = true
	}
	if spec, ok := entry.Val(dwarf.AttrSpecification).(dwarf.Offset); ok {
		info.specification = spec
		info.hasSpec = true
	}
	return info
}

func qualifyName(name string, scopeStack []activeScopeFrame) string {
	if len(scopeStack) == 0 {
		return name
	}
	var builder strings.Builder
	for _, scope := range scopeStack {
		builder.WriteString(scope.name)
		builder.WriteString("::")
	}
	builder.WriteString(name)
	return builder.String()
}

func resolveFunctionName(
	startOffset dwarf.Offset,
	unitDefs map[dwarf.Offset]dieNameInfo,
	data *dwarf.Data,
	lookupReader **dwarf.Reader,
) string {
	current := startOffset
	visited := make(map[dwarf.Offset]struct{}, 4)
	fallbackName := ""

	for range maxOriginChainDepth {
		if _, seen := visited[current]; seen {
			break
		}
		visited[current] = struct{}{}

		info, found := unitDefs[current]
		if !found {
			var ok bool
			info, ok = readCrossCUNameInfo(data, lookupReader, current)
			if !ok {
				break
			}
		}

		if info.linkageName != "" {
			return info.linkageName
		}
		if fallbackName == "" && info.qualifiedName != "" {
			fallbackName = info.qualifiedName
		}
		if info.hasOrigin {
			current = info.abstractOrigin
			continue
		}
		if info.hasSpec {
			current = info.specification
			continue
		}
		break
	}
	return fallbackName
}

func readCrossCUNameInfo(data *dwarf.Data, lookupReader **dwarf.Reader, offset dwarf.Offset) (dieNameInfo, bool) {
	if *lookupReader == nil {
		*lookupReader = data.Reader()
	}
	(*lookupReader).Seek(offset)
	entry, err := (*lookupReader).Next()
	if err != nil || entry == nil || entry.Offset != offset {
		return dieNameInfo{}, false
	}
	return extractDIENameInfo(entry, nil), true
}

func isDeclarationOrAbstract(entry *dwarf.Entry) bool {
	if decl, ok := entry.Val(dwarf.AttrDeclaration).(bool); ok && decl {
		return true
	}
	if entry.AttrField(dwarf.AttrInline) != nil {
		return true
	}
	return false
}

func resolveCallFile(entry *dwarf.Entry, lineFiles []*dwarf.LineFile) string {
	val, ok := entry.Val(dwarf.AttrCallFile).(int64)
	if !ok || val < 0 || int(val) >= len(lineFiles) {
		return ""
	}
	lineFile := lineFiles[val]
	if lineFile == nil || lineFile.Name == "" {
		return ""
	}
	return sanitizeUTF8(lineFile.Name)
}

func resolveCallLine(entry *dwarf.Entry) uint32 {
	val, ok := entry.Val(dwarf.AttrCallLine).(int64)
	if !ok || val <= 0 || uint64(val) > math.MaxUint32 {
		return 0
	}
	return uint32(val)
}

func convertRanges(rawRanges [][2]uint64, imageBase uint64) ([][2]uint32, int) {
	if len(rawRanges) == 0 {
		return nil, 0
	}
	converted := make([][2]uint32, 0, len(rawRanges))
	dropped := 0
	for _, rng := range rawRanges {
		start, end, ok := toRelativeRange(rng[0], rng[1], imageBase)
		if !ok {
			dropped++
			continue
		}
		converted = append(converted, [2]uint32{start, end})
	}
	return converted, dropped
}

func toRelativeRange(low uint64, high uint64, imageBase uint64) (uint32, uint32, bool) {
	if low >= high || low < imageBase {
		return 0, 0, false
	}
	relLow := low - imageBase
	relHigh := high - imageBase
	if relLow > math.MaxUint32 || relHigh > math.MaxUint32 {
		return 0, 0, false
	}
	return uint32(relLow), uint32(relHigh), true
}

func sanitizeUTF8(value string) string {
	if utf8.ValidString(value) {
		return value
	}
	return strings.ToValidUTF8(value, "\uFFFD")
}
