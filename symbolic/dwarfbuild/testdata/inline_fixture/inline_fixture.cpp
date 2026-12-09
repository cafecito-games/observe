#include "inline_helpers.h"

namespace game {

volatile int sink = 0;

__attribute__((noinline)) int plain_non_inlined(int value) {
    int doubled = value * 2;
    sink = doubled;
    return doubled;
}

__attribute__((noinline)) int caller_a(int value) {
    sink = value;
    return leaf_compute(value + 1);
}

__attribute__((noinline)) int caller_b(int value) {
    sink = value + 2;
    return leaf_compute(value + 10);
}

__attribute__((noinline)) int caller_nested(int value) {
    sink = value + 3;
    return middle_step(value + 4);
}

}  // namespace game
