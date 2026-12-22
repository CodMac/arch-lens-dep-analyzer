#define vec_of(T) std::vector<T>
#define TYPE_OF(x) typename x::type

int32 FPS() noexcept;
int GCD(int a, int b);
void LCM() const;

struct S {
    void FLAG() const;
    void OVERRIDE_LIKE() noexcept;
    virtual void PURE() = 0;
    int DATA();
    void DELETED() = delete;
};

vec_of(int) g_v;
using Alias = vec_of(int);
std::vector<vec_of(int)> tv;
TYPE_OF(Foo)::bar v;
