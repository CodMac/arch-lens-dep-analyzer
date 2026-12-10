/* 变量：全局/static/const/constexpr/thread_local/extern/alignas、auto、引用、指针、数组、结构化绑定。 */

/* 全局变量族 */
int g_counter;
static int g_static;
const int g_const = 1;
constexpr int g_constexpr = 2;
thread_local int g_tl;
extern int g_extern;
alignas(16) int g_aligned;

/* auto / 引用 / 指针 / 数组 */
auto g_auto = 1;
int& g_ref = g_counter;
int&& g_rref = 1;
int* g_ptr;
int** g_pptr;
const int* g_ptr_to_const;
int* const g_const_ptr = nullptr;
int g_arr[10];
int g_arr2[2][3];

/* 多声明器 */
int g_m1, g_m2, *g_m3;

/* 初始化形式 */
int g_brace{5};
int g_paren(6);

template <class T> struct Holder { Holder(T*); };
int make_value(int);

void var_user(int param) {
    /* 局部变量 */
    int local;
    static int local_static;
    const int local_const = 1;
    constexpr int local_constexpr = 2;
    thread_local int local_tl;

    /* auto 推导 */
    auto l_auto_int = 1;
    auto l_auto_ptr = &local;

    /* 引用与指针 */
    int& l_ref = local;
    int&& l_rref = 1;
    int* l_ptr = &local;
    int** l_pptr = &l_ptr;
    const int* l_cptr = &local;

    /* 数组 */
    int l_arr[5];
    int l_arr2[2][2];

    /* 多声明器 */
    int l_m1, l_m2, *l_m3;

    /* 结构化绑定（C++17） */
    int pair_like[2] = {1, 2};
    auto [sb_first, sb_second] = pair_like;

    /* 转换表达式实参：实为变量构造，不是函数声明（most vexing parse） */
    int l_cast_init(static_cast<int&&>(local));

    /* 具名类型实参：T x(Y(a)); 实为变量构造，不是函数声明 */
    Holder<int> l_vexing(make_value(local));

    /* 块作用域 */
    {
        int inner_block;
    }
}

/* 多参数 most vexing parse：T x(a, b); 在块作用域实为变量构造 */
struct MultiHolder { MultiHolder(int, int); };
void multi_user(int a, int b) {
    MultiHolder mh(a, b);
}

/* 单参数裸标识符 most vexing parse：T x(a); 在块作用域实为变量构造 */
struct SingleHolder { SingleHolder(int); };
void single_user(int count) {
    SingleHolder sh(count);
}

/* 单参数限定名实参 most vexing parse：T x(E::NUM); 实为变量构造 */
struct QualHolder { QualHolder(int); };
struct QualEnumHost { enum Field { QF_A, QF_NUM }; };
void qualified_user(int count) {
    QualHolder qh(QualEnumHost::QF_NUM);
}

/* 多参数含函数调用实参 most vexing parse：T x(f(), a); 实为变量构造 */
struct CallArgHolder { CallArgHolder(int, int); };
int call_arg_source();
void call_arg_user(int count) {
    CallArgHolder cah(call_arg_source(), count);
}

/* 单参数下标实参 most vexing parse：T x(a[i]); 实为变量构造 */
struct SubscriptHolder { SubscriptHolder(int); };
void subscript_user(char** argv) {
    SubscriptHolder sh(argv[1]);
}

/* 条件表达式初始化器：T x(cond ? a : b); 实为变量，不是函数声明 */
struct CondHolder { CondHolder(int); };
void cond_user(bool c, const CondHolder& a, const CondHolder& b) {
    const CondHolder& ch(c ? a : b);
}
