#define EXPECT_BEGIN \
    if (x) {
#define EXPECT_END \
    }
void f(void) {
    EXPECT_BEGIN
    g(1);
    EXPECT_END
}
void h(void) { EXPECT_BEGIN g(2); EXPECT_END }
