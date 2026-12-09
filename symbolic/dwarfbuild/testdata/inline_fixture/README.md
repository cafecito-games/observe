# Inline Fixture

Prebuilt 64-bit ELF shared object (`inline_fixture.elf`) compiled with known
inlining patterns for golden-file tests in `symbolic/dwarfbuild`:

- `game::plain_non_inlined(int)`: non-inlined C++ function
- `game::leaf_compute(int)`: header-defined (`inline_helpers.h`) function
  force-inlined into two distinct callers (`game::caller_a(int)` and
  `game::caller_b(int)`)
- `game::caller_nested(int)` -> `game::middle_step(int)` -> `game::leaf_compute(int)`:
  three-level inline nest with forward `DW_AT_abstract_origin` -> `DW_AT_specification`
  chains and `DW_AT_ranges`

## Reproduction

Compiler: `g++ (Ubuntu 13.3.0-6ubuntu2~24.04.1) 13.3.0`

```bash
g++ -shared -fPIC -O2 -g -gdwarf-4 -fno-exceptions -fno-rtti -nostdlib \
  -fdebug-prefix-map="$(pwd)=/build/inline_fixture" \
  inline_fixture.cpp -o inline_fixture.elf
```
