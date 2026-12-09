// 与 a.cpp 共享 main(int,char**) QN，且在 for 块内声明同名 datum，
// 用于验证局部变量查找不跨文件回退。
struct Datum {
    int value;
};

int main(int argc, char** argv) {
    for (int i = 0; i < 1; ++i) {
        Datum datum;
        datum.value = i;
    }
    return 0;
}
