// 二元运算符重载：a + b / a == b 应产 CALL 到成员 operator。
namespace op {

struct Vec {
    Vec operator+(const Vec& o) const;
    bool operator==(const Vec& o) const;
};

void use(Vec a, Vec b) {
    Vec c = a + b;
    bool same = a == b;
    int n = 1 + 2; // 内置类型，不产运算符 CALL
    (void)c;
    (void)same;
    (void)n;
}

} // namespace op
