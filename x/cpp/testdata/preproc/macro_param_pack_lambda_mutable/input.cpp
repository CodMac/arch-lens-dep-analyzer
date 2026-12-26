// 参数包 `...` 前的空白会让 tree-sitter-cpp 把整条声明判为 ERROR；
// 省略参数列表的 lambda `[x] mutable {` 也需要显式 `()`。
template<typename ...args_t>
[[nodiscard]] auto sprintf_like(const int& fmt, args_t&& ... args) -> int {
    (void)fmt;
    return (int)sizeof...(args);
}

int run(int x) {
    auto cb = [x] mutable {
        return x + 1;
    };
    return cb();
}
