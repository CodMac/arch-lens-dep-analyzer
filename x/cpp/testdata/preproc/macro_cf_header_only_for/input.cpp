// 控制流头宏：展开体只给 `for(...) for(...)` 头，语句体由调用点提供。
// 调用点后跟普通语句（非块）时也必须整段置空，否则残留宏调用被解析为 ERROR。
#define SCOPE_(init) for (int __once = 0; __once < 1; ++__once) for (init; false;)

void use(int);

void demo() {
    SCOPE_(int v = 42) use(v);
}
