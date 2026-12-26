#include "widget.hh"

int widget_use()
{
    Widget w;
    w.reset();
    return w.size() + widget_count;
}
