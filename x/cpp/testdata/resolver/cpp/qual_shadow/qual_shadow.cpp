/* 限定调用 std::max(...) 不受局部同名变量遮蔽。 */
namespace qs {

int use_qualified(int lo, int hi) {
    int max = lo;
    int min = hi;
    int a = std::max(lo, min);
    int b = std::max(max, hi);
    return a + b;
}

} // namespace qs
