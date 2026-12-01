/* 全局作用域调用与前导 ::；外部模板函数调用的 QN 归一化。 */

namespace gs {

int accept(int v) { return v; }

int caller() {
    // 全局作用域调用：不应命中同名 gs::accept（自指）。
    return ::accept(1);
}

void template_call() {
    // 外部模板函数调用：外部 QN 应剥离模板实参与内部空白。
    external_ns::async_initiate<CompletionToken, void(ec)>(init, token);
}

namespace tplns {
struct Box {
    template <typename T>
    static void put(T v) { (void)v; }
};
} // namespace tplns

void dependent_template_call() {
    // `::template` 消歧符：QN 应剥离 `template` 关键字与模板实参。
    tplns::Box::template put<int>(1);
}

namespace ali {
struct Real {
    struct Endpoint {
        int v;
    };
};
} // namespace ali

void alias_qualified() {
    // typedef 别名作限定符：接收者类型应展开为底层类型，而非别名自身 QN。
    typedef ali::Real rp;
    rp::Endpoint();
}

void member_template_call(tplns::Box &b) {
    // `obj.template f<X>` 成员访问：剥离 `template` 与模板实参。
    b.template put<int>(1);
}

void template_scope_call() {
    // 模板类型作 scope：QN 剥离模板实参（std::allocator<int>::allocate）。
    std::allocator<int>::allocate(1);
}

} // namespace gs
