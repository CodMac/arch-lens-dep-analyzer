TEST(AlphaSuite, First) {
  EXPECT_THROW(for (int i = 0; i < 3; ++i) { (void)i; }, std::length_error);
  int after = 1;
}
TEST(BetaSuite, Second) {
  int second = 2;
}
namespace ns { void tail() {} }
