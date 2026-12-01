/* 外部类型链式调用：常见标准库方法返回类型表恢复类型传播。 */
#include <string>

void chain(std::string s) {
    s.substr(1).append("x");
    s.substr(1).size();
}
