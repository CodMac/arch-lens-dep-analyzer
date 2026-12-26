#pragma once
// 与真实类 Foo 同名的全局命名空间：类型解析不得把它当作类型。
namespace Foo
{
int x;
}
// throw Exception(...) 中的 Exception 是模板参数，但存在同名命名空间。
namespace Catch
{
namespace Matchers
{
namespace Exception
{
}
}
}
