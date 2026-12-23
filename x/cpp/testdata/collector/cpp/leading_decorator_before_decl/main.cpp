// 装饰行（裸宏调用/对象式宏/@指令）紧跟各类声明关键字时，tree-sitter 会把
// 两者粘连误解析：关键字被当成元素名、真实名进 ERROR、类体被当成函数体。
// 归一化应等长置空装饰行，使后续声明被正确解析。
#define DECL_MACRO(x) const int &x() { static const int c = 0; return c; }

OBJ_LIKE_MACRO
DECL_MACRO(m0)
namespace N0 { int a; }

DECL_MACRO(m1)
class C1 { public: int a; void f(); };

DECL_MACRO(m2)
struct S2 { int b; };

DECL_MACRO(m3)
union U3 { int i; float f; };

DECL_MACRO(m4)
enum E4 { X, Y };

DECL_MACRO(m5)
template <class T> T tf(T v) { return v; }

DECL_MACRO(m6)
typedef int MyInt;

DECL_MACRO(m7)
using AliasT = int;

DECL_MACRO(m8)
extern "C" { int cfun(); }

@end
namespace OcNs { int q; }

// 文件作用域其余声明关键字：static / constexpr / inline / thread_local。
DECL_MACRO(s0)
static int static_var;

DECL_MACRO(s1)
constexpr int constexpr_var = 1;

DECL_MACRO(s2)
inline int inline_fun() { return 2; }

DECL_MACRO(s3)
thread_local int tls_var = 3;

// 类体内对象式宏紧跟 virtual 成员声明：virtual 是声明起始关键字，
// 装饰行应被置空，成员方法声明正确归属类。
DECL_MACRO(s4)
class VC4 {
public:
    OBJ_LIKE_MACRO
    virtual void vf4();
    explicit VC4(int v);
};

// 装饰行紧跟访问说明符：Q_OBJECT 类宏被置空，public/private 正常，成员正确归属，
// 且不得产以访问说明符命名的幻影字段。
DECL_MACRO(s5)
class AC5 {
    OBJ_LIKE_MACRO
public:
    void af5();
private:
    int av5;
};

// 装饰行紧跟析构/运算符声明器（恢复能力差，必须置空装饰行）。
DECL_MACRO(s6)
class OP6 {
    OBJ_LIKE_MACRO
    ~OP6();
    OBJ_LIKE_MACRO2
    OP6& operator=(const OP6&);
    OBJ_LIKE_MACRO3
    operator int() const;
};
