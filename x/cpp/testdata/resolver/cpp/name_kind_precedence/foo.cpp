#include "foo.h"
#include "others.h"

Foo *makeFoo()
{
    return new Foo;
}

template <class Exception>
void thrower()
{
    throw Exception();
}
