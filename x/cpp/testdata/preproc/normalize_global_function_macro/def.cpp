#define swap(a, i, j) { int t = a[i]; a[i] = a[j]; a[j] = t; }

void local_helper(int *a) {
    swap(a, 0, 1);
}
