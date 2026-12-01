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

} // namespace gs
