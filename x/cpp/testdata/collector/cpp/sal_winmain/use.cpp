// Windows SAL 标注宏（未包含 sal.h）出现在形参中，不应把 WinMain 解析成变量。
int APIENTRY _tWinMain(_In_ HINSTANCE hInstance,
    _In_opt_ HINSTANCE hPrevInstance,
    _In_ LPTSTR lpCmdLine,
    _In_ int nCmdShow)
{
    (void)hInstance;
    (void)hPrevInstance;
    (void)lpCmdLine;
    return nCmdShow;
}
