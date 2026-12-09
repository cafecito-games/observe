# Object Front-End Test Fixtures

Small, direct-fetchable binary fixtures (no Git LFS) used by tests in
`symbolic`, `symbolic/machodwarf`, and `symbolic/elfdwarf`:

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
