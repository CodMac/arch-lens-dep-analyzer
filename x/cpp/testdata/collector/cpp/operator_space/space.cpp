/* 运算符与符号之间的空白不改变运算符身份：
   `operator ()` / `operator =` / `operator ==` 的 QN 必须与紧凑写法一致。 */

namespace opspace {

struct S {
    S& operator =(const S&) { return *this; }
    bool operator ==(const S&) const { return true; }
    int operator ()(int x) const { return x; }
    static void* operator new(unsigned long) { return nullptr; }
    static void operator delete(void*) {}
};

} // namespace opspace
