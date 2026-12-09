#ifndef INLINE_HELPERS_H
#define INLINE_HELPERS_H

namespace game {

extern volatile int sink;

__attribute__((always_inline)) inline int leaf_compute(int value) {
    int result = value * 3 + 7;
    sink = result;
    return result;
}

__attribute__((always_inline)) inline int middle_step(int value) {
    int adjusted = value + 5;
    sink = adjusted;
    return leaf_compute(adjusted);
}

}  // namespace game

#endif
