
#define EASTL_MOVE(x) ((x))
struct T { T(void* p); };
void f(void* a) {
    T temp(EASTL_MOVE(a));
    (void)temp;
}
