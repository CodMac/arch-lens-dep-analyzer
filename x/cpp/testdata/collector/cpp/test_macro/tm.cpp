/* 测试框架宏：TEST/TEST_F/TEST_P/TYPED_TEST/TYPED_TEST_P 的测试体应恢复为
   void 函数，函数名取首个实参（套件名），体内局部变量挂在正确函数下。 */
TEST(PlainSuite, PlainCase) {
    int plain = 1;
}

TEST_F(FixtureSuite, FixtureCase) {
    int fixed = 2;
}

TEST_P(ParamSuite, ParamCase) {
    int param = 3;
}

TYPED_TEST(TypedSuite, TypedCase) {
    int typed = 4;
}

TYPED_TEST_P(TypedParamSuite, TypedParamCase) {
    int typedParam = 5;
}

TEST_F(FixtureSuite, SecondCase) {
    int second = 6;
}
