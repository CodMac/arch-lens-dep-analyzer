/* 类外定义经 using-directive 引入命名空间：QN 应补全命名空间前缀。 */
#ifndef LINKER_OUT_OF_LINE_USING_H
#define LINKER_OUT_OF_LINE_USING_H
namespace olu {
class Buf {
public:
    static const int kSize;
    struct Inner;
    int get();
};
}
#endif
