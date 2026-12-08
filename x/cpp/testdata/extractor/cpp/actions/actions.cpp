/* 动作关系样例：各动作形态。 */
#include "actions.h"

namespace act {

int free_fn(int a) { return a; }
int free_fn(int a, int b) { return a + b; }

int ns_free() { return 0; }

namespace inner {
int ns_free() { return 1; }
}

int Target::get() const { return field; }
void Target::set(int v) { field = v; }

Widget::Widget() : count(0) {}
Widget::Widget(int v) : count(v) {}
Widget::~Widget() {}

void Widget::draw() {}

void Widget::setItem(int i, int v) { this->items[i] = v; }

Widget *Widget::create() { return new Widget(); }

Widget &Widget::operator=(const Widget &o) {
    count = o.count;
    return *this;
}

int Widget::operator()(int x) { return x + count; }

/* --- Call 各接收者形态 --- */
int caller(int n) {
    int a = free_fn(n);                    // 自由函数（重载按实参个数）
    int b = free_fn(n, 1);
    int c = ns_free();                     // 当前命名空间
    int d = inner::ns_free();              // 限定命名空间
    Widget w;
    w.draw();                              // 成员
    Widget *p = Widget::create();          // 静态成员
    p->draw();                             // 指针成员
    Target t;
    t.set(n);
    int e = t.get();                       // const 成员
    int f = w(n);                          // operator()
    return a + b + c + d + e + f;
}

/* --- Create + 构造器 CALL --- */
Widget *maker() {
    Widget *a = new Widget();
    Widget *b = new Widget(3);
    return a;
}

/* --- 构造器尾部默认形参：new T(a) 应选中 T(int,int=0) --- */
struct TailCtor {
    TailCtor(int a, int b = 0) : x(a), y(b) {}
    int x;
    int y;
};

TailCtor *tail_maker() { return new TailCtor(1); }

/* --- Cast 各形态 --- */
void caster(void *raw, Base *bp) {
    Target *c1 = (Target *)raw;            // C 风格
    Target *c2 = static_cast<Target *>(raw);
    Base *c3 = dynamic_cast<Base *>(raw);
    const Target *c4 = const_cast<const Target *>(c2);
    Target *c5 = reinterpret_cast<Target *>(raw);
    (void)bp;
    (void)c1; (void)c2; (void)c3; (void)c4; (void)c5;
}

/* --- 括号操作数 C 风格强转 (T)(x)：tree-sitter 解析为 call_expression --- */
Target *paren_caster(void *raw) { return (Target *)(raw); }

/* --- 成员函数指针类型转换：类型内的 call_expression 不得产幻影 CALL --- */
void member_cast(Target *t) {
    int (Target::*getter)() const = &Target::get;
    void (Target::*setter)(int) = &Target::set;
    (void)static_cast<int (Target::*)() const>(getter);
    (void)static_cast<void (Target::*)(int)>(setter);
    (void)t;
}

/* --- Assign 各形态 --- */
void assigner(Target *t, int n) {
    int local = n;                         // 初始化
    local = n + 1;                         // 赋值
    t->field = local;                      // 字段赋值
    local += 2;                            // 复合赋值
    Target copy;
    copy = *t;                             // 拷贝赋值
    (void)copy;
    (void)local;
}

/* --- 括号解引用下标赋值：(*p)[0] = v --- */
void deref_index_assign(int **p, int n) {
    (*p)[0] = n;
}

/* --- 指针算术/自增解引用赋值：*(p + n) = v / *(p++) = v --- */
void deref_ptr_arith_assign(int *p, int n) {
    *(p + n) = n;
    *(p++) = n;
}

/* --- Use 各形态 --- */
int user(Target *t, int n) {
    int local = n;
    int a = t->field;                      // 字段读取
    int b = local;                         // 变量读取
    int c = t->get();                      // 方法调用（非 USE）
    return a + b + c;
}

/* --- Throw 各形态 --- */
void thrower(int mode) {
    if (mode == 0) {
        throw new MyError();               // throw new T
    }
    if (mode == 1) {
        throw MyError();                   // throw T(...)
    }
    MyError e;
    e.code = mode;
    throw e;                               // throw var
}

/* --- 链式调用 f()(a)(b)：只对最内层函数产一条 CALL --- */
void chained_call() {
    free_fn(1)(2)(3);
}

/* --- 花括号临时对象调用 T{}(args)：目标为 operator()，不是 T{} 原文 --- */
struct Functor {
    int operator()(int x) const { return x; }
};

int brace_call() {
    return Functor{}(1);
}

/* --- 立即调用 lambda：CALL 目标为 Lambda 元素，不是源码原文 --- */
int iife() {
    return []() consteval { return 1; }();
}

int ns_table = []() consteval { return 7; }();

/* --- most vexing parse：T x(Y(a)); 实为变量构造，产 Y 的 CALL 与 a 的 USE --- */
struct Holder {
    explicit Holder(int v) : value(v) {}
    int value;
};

int GetValue(int v) { return v; }
int vexing_arg = 1;

void vexing_caller() {
    Holder h(GetValue(vexing_arg));
    (void)h;
}

/* --- 多参数 most vexing parse：T x(a, b); 实为变量构造，产构造器 CALL 与实参 USE --- */
struct MultiThing {
    MultiThing(int a, int b) : x(a), y(b) {}
    int x;
    int y;
};

void vexing_multi_caller() {
    int mvp_left = 1;
    int mvp_right = 2;
    MultiThing thing(mvp_left, mvp_right);
    (void)thing;
}

/* --- 单参数裸标识符 most vexing parse：T x(a); 实为变量构造，产构造器 CALL 与实参 USE --- */
struct SingleThing {
    explicit SingleThing(int a) : x(a) {}
    int x;
};

void vexing_single_caller() {
    int mvp_count = 3;
    SingleThing single(mvp_count);
    (void)single;
}

/* --- 单参数限定名实参 most vexing parse：T x(E::NUM); 实为变量构造，产构造器 CALL 与实参 USE --- */
enum QualField { QF_A, QF_NUM };

void vexing_qual_caller() {
    SingleThing qual(QualField::QF_NUM);
    (void)qual;
}

/* --- 多参数含函数调用实参 most vexing parse：T x(f(), a); 实为变量构造 --- */
int vexing_call_source() { return 4; }

void vexing_call_arg_caller() {
    int mvp_tail = 5;
    MultiThing thing(vexing_call_source(), mvp_tail);
    (void)thing;
}

/* --- 间接调用 (*f())()：只产内层 f 的 CALL，不重复记为对 f 的调用 --- */
int vexing_rng_value() { return 1; }
int (*vexing_rng_ptr())() { return vexing_rng_value; }

void vexing_indirect_caller() {
    (*vexing_rng_ptr())();
}

/* --- using 引入的外部类型构造调用：不得退化为全局短名命中同名函数 --- */
int path(int v) { return v; }

void using_ext_type_caller(int arg) {
    using boost::filesystem::path;
    path(arg);  // 外部类型 boost::filesystem::path 的临时对象构造，不是 path(int) 调用
}

/* --- 基本类型函数式转换 unsigned(x)/int(x)：不是函数调用 --- */
int primitive_cast(int n) {
    return int(n) + unsigned(n);
}

/* --- 构造器临时对象链式成员调用：T(n).m() 的接收者类型为 T --- */
struct ChainCtor {
    ChainCtor(int v) : x(v) {}
    int get() const { return x; }
    int x;
};

int chain_ctor_chain(int n) {
    return ChainCtor(n).get();
}

/* --- 限定名智能指针包装：internal::scoped_ptr<T> 的 -> 解包到 T --- */
namespace internal {
template <typename T>
struct scoped_ptr {
    T* operator->() const;
};
}

struct HasWrappedPtr {
    internal::scoped_ptr< ::std::string> s;
    int len() const { return s->size(); }
};

} // namespace act

/* --- 前导 :: 的全局函数调用：::g_global_fn 命中全局源码函数 --- */
int g_global_fn(int v) { return v; }

int g_lead_global(int n) {
    return ::g_global_fn(n);
}
