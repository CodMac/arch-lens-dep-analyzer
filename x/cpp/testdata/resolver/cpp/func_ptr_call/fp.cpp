/* 函数指针变量调用：fp(args) 按初始化器绑定的函数解析。 */
namespace fp {

int add(int a, int b);
int sub(int a, int b);

int use() {
    int (*op)(int, int) = add;
    int (*op2)(int, int) = &sub;
    return op(1, 2) + op2(3, 4);
}

} // namespace fp
