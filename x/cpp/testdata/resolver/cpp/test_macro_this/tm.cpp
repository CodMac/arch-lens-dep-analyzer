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
