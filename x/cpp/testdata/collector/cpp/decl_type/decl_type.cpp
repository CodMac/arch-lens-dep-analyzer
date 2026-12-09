/* 完整声明类型 decl_type：保留 cv/指针/引用/数组/函数指针，raw_type 仍为基类型。 */

namespace dt {

int plain;
int *ptr;
const int cint = 0;
int * const cptr = 0;
int &ref = plain;
int arr[4];
void (*fp)(int);
void (*fp_named)(int sz);
int multi_a, *multi_b, multi_c[2];

struct Holder {
    int *p;
    const int &r;
    int arr[3];
};

struct FpHolder {
    void (*cb)(size_t n);
};

typedef int dt_count;
struct AliasHolder {
    dt_count n;
};

void use(int *p, const int &r, int arr[]) {
    int *lp = p;
    (void)lp;
    (void)r;
    (void)arr;
}

} // namespace dt
