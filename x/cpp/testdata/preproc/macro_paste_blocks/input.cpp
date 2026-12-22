#define TEST_CASE(name) void test_##name()
#define BOOST_AUTO_TEST_CASE(name) void boost_test_##name()
#define SCENARIO(name) void scenario_##name()
#define CAT(a,b) a##b
#define VERSIONED_NAME(x) prefix_##x
TEST_CASE(alpha) { int a = 1; }
BOOST_AUTO_TEST_CASE(beta) { int b = 2; }
SCENARIO(gamma) { int c = 3; }
CAT(Foo,Bar) g_v;
void f() { VERSIONED_NAME(x) = 1; }
