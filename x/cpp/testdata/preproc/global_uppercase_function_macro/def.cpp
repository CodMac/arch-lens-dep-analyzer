#define SWAP(a, b) __attribute__((unused))

void local_def(int a, int b) {
    SWAP(a, b);
}
