// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

static inline __attribute__((always_inline)) int twice(int n) {
    return n * 2;
}

__attribute__((noinline)) int sample(int n) {
    int value = twice(n);
    return value ^ 123;
}
