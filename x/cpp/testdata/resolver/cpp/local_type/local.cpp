/* 函数内局部类型作接收者：成员调用/字段读取应解析到局部类型成员，
   而非退化为外部 o::get / o::v。 */

void run_local() {
    struct Local {
        int v;
        int get() const { return v; }
    };
    Local o;
    o.get();
    int x = o.v;
    (void)x;
}
