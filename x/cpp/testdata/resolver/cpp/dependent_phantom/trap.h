#pragma once

// 诱导弹：与模板形参同名的真实类型/别名，全部定义在无关命名空间。
// 任何把模板形参（A/Dtype/Allocator/...）当作真实类型跨文件解析的行为，
// 都会命中这里的成员，从而在 CALL/USE/CAST/TYPE_ARG 上暴露幻影目标。
namespace trap {

struct A {
    static void make();
    void inst();
    static int value;
};

struct Dtype {
    static void make();
    void inst();
    static int value;
};

// 单大写字母真实类型（故意与本文件外的模板形参 T 同名）。
struct T {
    static void make();
    void inst();
};

struct Allocator {
    static void make();
    void inst();
};

struct Traits {
    using type = Dtype;
    static void make();
};

struct N {
    static void make();
};

using B = A;

} // namespace trap
