#define API_NOEXCEPT noexcept
#define API_OVERRIDE override
#define vec_of(T) std::vector<T>
#define TYPE_OF(x) typename x::type

int A() noexcept;
int B() throw();
int C() __attribute__((noreturn));
int D() API_NOEXCEPT;
auto E() -> int;
void F() requires true;

struct S {
    void K() const;
    void L() override;
    void M() = 0;
    void N() = delete;
    void O() = default;
    void P() &;
    void Q() && noexcept;
    void R() API_OVERRIDE;
};

struct FOO {
    FOO();
    ~FOO();
    void BAR() const;
    void BAZ() final;
};

static int SFOO();
inline int IFOO() noexcept;
constexpr int CFOO2() noexcept;

virtual void VFOO() const = 0;

void FOO::BAR() const {}
int MULTI(int a,
          int b) noexcept;

int G(int (*cb)(int));
void (*FP(int))(int);

vec_of(int) w;
TYPE_OF(X) v;
TYPE_OF(X) const *p;
TYPE_OF(X) &r;
TYPE_OF(X) &&rr;
TYPE_OF(X) arr[3];
TYPE_OF(X)::nested n;
TYPE_OF(X) (*fp)(int);
using Alias = vec_of(int);

void calls()
{
    A();
    D();
}
