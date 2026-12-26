#pragma once

class Widget
{
public:
    int size() const;
    void reset();
};

extern int widget_count;

// 声明头末尾包含实现头（seastar 的 Foo.hh → Foo-impl.hh 形态）：
// 定义写在 impl 头中，包含 widget.hh 的 TU 先看到声明再看到定义，
// 二者属于同一翻译单元，应建 ImplLink。
#include "widget-impl.hh"
