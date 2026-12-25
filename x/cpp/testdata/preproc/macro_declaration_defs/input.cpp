// 宏生成函数声明/定义（yomm2 风格的方法 DSL）：宏体不可展开，靠调用点形态
// `MACRO(ret, name, (params)) { }` / `... ;` 识别并等长改写为普通函数。
#define DEFINE_METHOD(...) 0
#define DECLARE_METHOD(...) 0
#define REGISTER(...) do {} while (0)

struct Animal {};
struct Dog : Animal {};

DECLARE_METHOD(int, speak, (const Animal&));

DECLARE_METHOD(int, speak, (const Dog&));

struct container {
    DECLARE_METHOD(int, static_speak, (const Animal&));
};

DEFINE_METHOD(int, speak, (const Animal& animal)) {
    return 1;
}

DEFINE_METHOD(int, speak, (const Dog& dog)) {
    return 2;
}

DEFINE_METHOD(container, int, static_speak, (const Animal& animal)) {
    return 3;
}

struct widget {
    DECLARE_METHOD(int, draw, (const Animal&));
};

// 限定名实参：合成类外成员定义。
DEFINE_METHOD(int, widget::draw, (const Animal& animal)) {
    return 4;
}

BOOST_AUTO_TEST_CASE(sc) {
    int x = speak(Dog());
    (void)x;
}

REGISTER(Animal, Dog);
