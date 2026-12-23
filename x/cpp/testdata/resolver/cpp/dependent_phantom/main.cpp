#include "trap.h"

#include <memory>
#include <vector>

namespace app {

// ============================================================================
// 场景组 1：模板形参被当作真实类型跨文件解析（dependent type 泄漏）
// ============================================================================

// S1 单字母模板形参作为限定接收者。
template <typename A>
struct S1 {
    void f() { A::make(); }
};

// S2 多字母模板形参：限定接收者 + 局部变量成员调用。
template <typename Dtype>
struct S2 {
    void f() {
        Dtype::make();
        Dtype d;
        d.inst();
    }
};

// S3 非类型模板形参（int N）作为限定接收者。
template <int N>
struct S3 {
    void f() { N::make(); }
};

// S4 函数模板内局部变量声明为模板形参类型。
template <typename Dtype>
void s4() {
    Dtype d;
    d.inst();
}

// S5 别名指向模板形参：using B = A; B::make()。
template <typename A>
struct S5 {
    using B = A;
    void f() { B::make(); }
};

// S6 方法返回类型是模板形参：get().inst()。
template <typename Dtype>
struct S6 {
    Dtype get();
    void f() { get().inst(); }
};

// S7 转换为模板形参后的成员调用：static_cast<Dtype>(p).inst()。
template <typename Dtype>
struct S7 {
    void f(void *p) { static_cast<Dtype>(p).inst(); }
};

// S8 容器元素类型是模板形参：v.at(0).inst()。
template <typename Dtype>
struct S9 {
    void f() {
        std::vector<Dtype> v;
        v.at(0).inst();
    }
};

// S10 智能指针内层是模板形参：p->inst()。
template <typename Dtype>
struct S10 {
    void f() {
        std::shared_ptr<Dtype> p;
        p->inst();
    }
};

// S11 using 别名底层是模板形参：value_type::make()。
template <typename Dtype>
struct S11 {
    using value_type = Dtype;
    void f() { value_type::make(); }
};

// S12 模板形参的嵌套依赖类型：typename Dtype::type。
template <typename Dtype>
struct S12 {
    void f() {
        typename Dtype::type x;
        Dtype::value = 1;
    }
};

// S13 模板形参作为基类：struct S13 : A。
template <typename A>
struct S13 : A {
    void f() { A::make(); }
};

// S14 模板形参作为形参类型。
template <typename Dtype>
void s14(Dtype x) {
    (void)x;
}

// S15 模板形参指针接收者。
template <typename Dtype>
struct S15 {
    void f(Dtype *p) { p->inst(); }
};

// S16 模板形参限定成员值使用。
template <typename A>
void s16() {
    int v = A::value;
    (void)v;
}

// S17 嵌套依赖类型别名：using T2 = typename Dtype::type。
template <typename Dtype>
struct S17 {
    using T2 = typename Dtype::type;
    void f() {
        T2 x;
        (void)x;
    }
};

// S18 C 风格转换到模板形参后的成员调用。
template <typename Dtype>
struct S18 {
    void f(void *p) { ((Dtype *)p)->inst(); }
};

// ============================================================================
// 场景组 2：源码类型缺成员时合成幻影外部符号
// ============================================================================

struct Base {
    int baseField;
    void realInBase();
};

struct Derived : Base {};

void ph1(Derived &d, Base &b) {
    d.nope();       // 源码类型（基类亦为源码）无该成员：不得产幻影外部方法
    d.realInBase(); // 应命中 Base::realInBase
    b.nope();       // 源码类型无该成员
}

struct H {
    Base base;
    void f() {
        base.nope();
        base.realInBase();
    }
};

struct R2 {
    int x;
    void f() {
        this->nope();
        R2::nope();
    }
};

typedef Base R3;
using R4 = Base;

void ph2(R3 &r3, R4 &r4) {
    r3.nope();
    r4.nope();
    r3.realInBase();
}

struct F {
    int cb;
};

void ph3(F &f) {
    f.cb(); // 字段非函数指针，不可调用：不得合成 F::cb 外部方法
}

enum class E { A };

void ph4() {
    (void)E::A;
    (void)E::B; // 枚举无该常量：不得产幻影 USE
}

// R5 (*this).nope()：点号 receiver 是 this 解引用。
struct R5 {
    void f() { (*this).nope(); }
};

struct Real2 {
    void ok();
};

// 指针/数组/链式返回的源码类型缺成员。
void ph5(Real2 *p, Real2 *arr) {
    p->nope();
    arr[0].nope();
    p->ok();
}

Real2 makeR2();

void ph6() {
    makeR2().nope();
    makeR2().ok();
}

// 外部基类仍应允许外部方法（收紧不误伤）。
struct Ext : std::vector<int> {};

// 外部基类的多层继承同样应允许外部方法。
struct Ext2 : Ext {};

void ok1(Ext &e) {
    e.push_back(1);
}

void ok3(Ext2 &e) {
    e.push_back(2);
}

void ok2(std::vector<int> &v) {
    v.push_back(1);
}

} // namespace app
