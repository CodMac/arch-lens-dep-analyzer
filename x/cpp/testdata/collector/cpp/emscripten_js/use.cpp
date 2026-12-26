// Emscripten JS 内嵌宏（未包含 emscripten.h）：EM_JS 展开为函数定义，EM_ASM* 为表达式/语句。
EM_JS(int, canvas_create, (int width, int height, double scale), { return Module.wui.surface(width, height, scale); });
EM_JS(void, canvas_free, (int id), { Module.wui.surfaces.delete(id); });

namespace app
{
int use(void)
{
    int id = canvas_create(1, 2, 1.0);
    EM_ASM({ Module.app.touch(); });
    canvas_free(id);
    return id + EM_ASM_INT({ return 1 === 1; });
}
}
