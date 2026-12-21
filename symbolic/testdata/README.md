# Object Front-End Test Fixtures

Small, direct-fetchable binary fixtures (no Git LFS) used by tests in
`symbolic`, `symbolic/machodwarf`, `symbolic/elfdwarf`, and `symbolic/pedwarf`:

- `elf/libsample.so`: unstripped 64-bit ELF shared object with deterministic
  20-byte GNU build ID (`0102030405060708090a0b0c0d0e0f1011121314`) and DWARF v4.
- `elf/matched/libsample.so` and `elf/matched/libsample.so.debug`: stripped
  shared object paired with its matching `.debug` companion (`objcopy
  --only-keep-debug` / `--strip-debug`).
- `elf/mismatched/libsample.so` and `elf/mismatched/libsample.so.debug`:
  stripped shared object paired with a `.debug` companion carrying a different
  GNU build ID (`a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4`).
- `elf/no_build_id.so`: ELF shared object linked with `-Wl,--build-id=none`.
- `elf/short_build_id.so`: ELF shared object linked with an 8-byte build ID
  (`-Wl,--build-id=0x0102030405060708`).
- `elf/stripped_alone.so`: stripped ELF shared object with no adjacent `.debug`.
- `elf/not_an_object.so`: plain text file with a `.so` extension.
- `macho/thin_arm64.macho`: minimal 64-bit arm64 Mach-O with `LC_UUID`
  (`11223344-5566-7788-99aa-bbccddeeff01`), `__TEXT` vmaddr `0x100000000`, and
  DWARF v4 sections (`__debug_info`, `__debug_abbrev`, `__debug_line`,
  `__debug_str`).
- `macho/fat_universal.macho`: universal (fat) Mach-O containing `amd64` and
  `arm64` slices (ordered `amd64` first in the fat header to verify
  deterministic sorting).
- `macho/no_uuid.macho`: 64-bit arm64 Mach-O without `LC_UUID`.
- `macho/no_dwarf.macho`: 64-bit arm64 Mach-O with `LC_UUID` and no `__DWARF`.
- `macho/fake_java.class`: 12-byte Java class header (`0xcafebabe`) used to
  verify fat Mach-O magic disambiguation.
- `mixed/`: directory containing `SampleApp.dSYM`, a matched
  `libsample.so`/`libsample.so.debug` pair, and an unrelated `README.txt`.

## MinGW PE fixtures

Run `symbolic/testdata/pe/generate.sh` from the repository root with the
`x86_64-w64-mingw32` cross tools on PATH. The checked-in outputs used
`x86_64-w64-mingw32-gcc-posix` (GCC 13-posix) and GNU binutils 2.41.90.20240122.
Tests read the files directly and require no cross tools.

- `pe/sample.dll` and `pe/sample.exe` contain optimized DWARF 5 from `pe/sample.c`.
  The DLL uses the fixed GUID observed by the
  [SDK probe](https://github.com/cafecito-games/observe-sdk-godot/issues/53).
  The EXE has a different GUID and preferred image base.
- `pe/split/sample.dll` and `pe/split/sample.dll.debug` reproduce the
  [objcopy and strip sequence](https://github.com/cafecito-games/observe-sdk-godot/blob/3582264/spikes/windows/build.sh#L44-L46).
  The PE debug file keeps the CodeView record with a different raw pointer.
- `x86_64-w64-mingw32-addr2line -fi -e pe/sample.dll 0x2a9af1000` from this
  directory reports `twice` on line 5 inlined into `sample` on line 9.
  The equivalent EXE address is `0x140001000`. Both are RVA `0x1000`.
