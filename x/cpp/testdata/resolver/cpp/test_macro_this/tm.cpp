/* 测试宏合成函数体中的 this-> 应绑定到测试套件类，而不是命名空间内
   同名成员（Other::value_）。Fixture 与 Other 含同名字段用于制造歧义。 */
namespace ns {

struct Fixture {
    int value_;
};

struct Other {
    int value_;
};

TEST_F(Fixture, FirstCase) {
    this->value_ = 1;
}

TEST_F(Fixture, SecondCase) {
    this->value_ = 2;
}

}  // namespace ns

/* TYPED_TEST 测试体中的 TypeParam 是 fixture 的类型参数，不是外部函数：
   TypeParam(3) 是函数式转换，不应产 CALL。 */
struct TypedFixture {
    int value_;
};

TYPED_TEST(TypedFixture, CastCase) {
    const TypeParam tolerance = TypeParam(3);
    (void)tolerance;
}

TYPED_TEST(TypedFixture, CallTemplateArgCase) {
    int n = 0;
    TypeParam v = make_value<TypeParam>(n);
    (void)v;
}

TYPED_TEST(TypedFixture, TypedefCase) {
    typedef TypeParam LocalT;
    LocalT x = 0;
    (void)x;
}

TYPED_TEST(TypedFixture, StaticCastCase) {
    void* raw = 0;
    TypeParam* p = static_cast<TypeParam*>(raw);
    (void)p;
}

TYPED_TEST(TypedFixture,
    MultilineCase) {
    int y = 0;
    (void)y;
}
