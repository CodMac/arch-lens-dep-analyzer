/* 类外定义的运算符：QN 由 scope + name 结构化拼接，
   `Holder::operator new` / `Holder::operator delete` 的名字部分必须保留空格，
   不能经去空白归一成 `operatornew` / `operatordelete`。 */

namespace outof {

struct Holder {
    static void* operator new(unsigned long);
    static void operator delete(void* p);
    Holder& operator=(const Holder&);
};

void* Holder::operator new(unsigned long) { return nullptr; }
void Holder::operator delete(void* p) {}
Holder& Holder::operator=(const Holder&) { return *this; }

} // namespace outof
