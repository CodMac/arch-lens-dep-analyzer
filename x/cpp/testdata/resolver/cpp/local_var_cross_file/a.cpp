// 跨文件同名 main 的局部变量：a.cpp 的 datum 声明在 main 作用域，
// 使用点在 for 块内；不得跨文件命中 b.cpp 的 main::block$1::datum。
struct Datum {
    int value;
};

void take(Datum* d);

int main(int argc, char** argv) {
    Datum datum;
    for (int i = 0; i < 1; ++i) {
        take(&datum);
    }
    return 0;
}
