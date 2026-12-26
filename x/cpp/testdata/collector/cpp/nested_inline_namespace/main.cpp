// C++20 嵌套命名空间中的 inline 关键字是修饰符，不是名字段。
namespace Qt_::A::inline B {}
namespace Qt_ { namespace A::inline B::inline C {} }
