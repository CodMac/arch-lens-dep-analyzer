// 自由函数形式的二元运算符重载：a + b → operator+(A, B)。
namespace fo {

struct Money {
    int v;
};

Money operator+(const Money& a, const Money& b);
bool operator==(const Money& a, const Money& b);

void use(Money a, Money b) {
    Money c = a + b;
    bool same = a == b;
    (void)c;
    (void)same;
}

} // namespace fo
