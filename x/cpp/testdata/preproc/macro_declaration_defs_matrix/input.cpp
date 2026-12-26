// 宏生成函数声明/定义的高维形态矩阵：
//   1) 声明符后缀：const / & / noexcept / override / final / = 0 / = default / = delete /
//      尾置返回类型 / 函数 try 块；
//   2) 形参元组后仍有实参（后置属性）——名/形参必须取元组紧邻者；
//   3) 元组后带返回类型实参——名字不能取到末尾类型；
//   4) operator / 析构 / 模板方法名；
//   5) 行首 template<...> 前缀；
//   6) 函数体内的同形表达式语句宏不得被改写为伪函数。
#define DEFINE_METHOD(...) 0
#define DECLARE_METHOD(...) 0
#define NOTICE(a, b) 0

struct base {};

struct api {
    DECLARE_METHOD(int, get, (int i)) const;
    DECLARE_METHOD(int, ref, (int i)) &;
    DECLARE_METHOD(int, nx, (int i)) noexcept;
    DECLARE_METHOD(int, ov, (int i)) override;
    DECLARE_METHOD(int, fnl, (int i)) final;
    DECLARE_METHOD(void, pure, (int i)) = 0;
    DECLARE_METHOD(void, defd, (int i)) = default;
    DECLARE_METHOD(void, deld, (int i)) = delete;
    DECLARE_METHOD(int, tr, (int i)) -> int;
    DEFINE_METHOD(int, trdef, (int i)) -> int { return i; }
    DEFINE_METHOD(void, ftry, (int i)) try { (void)i; } catch (...) {}
};

// 后置属性实参：形参元组不是最后一个实参。
DEFINE_METHOD(int, with_attr, (int a), (some_attr)) {
    return a;
}

// 元组后还有返回类型实参：名字应取元组紧邻的 f，而不是末尾 MyRet。
DECLARE_METHOD(f, (int a), MyRet);

struct ops {
    DEFINE_METHOD(bool, operator==, (const ops& o)) { return this == &o; }
    DEFINE_METHOD(void, ~ops, ()) {}
    DEFINE_METHOD(void, get<int>, (int i)) { (void)i; }
};

// 行首 template<...> 前缀。
template <class T> DEFINE_METHOD(void, tmpl_method, (T v)) { (void)v; }

// 函数体内表达式语句宏（形态与声明宏相同）不得被改写为伪函数声明。
inline void body_use(int x) {
    int y = 0;
    NOTICE(x, (y));
}
