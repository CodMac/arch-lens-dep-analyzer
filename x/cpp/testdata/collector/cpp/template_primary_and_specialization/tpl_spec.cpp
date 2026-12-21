/*
模板特化元数据边界：区分「主模板类外成员定义」与「真正的特化」。
- 主模板类外成员定义 `template<class T> void Box<T>::f()` 的 `<T>` 只是外层模板形参，
  不是具体实参，不得给成员/方法写入 is_specialization / specialization_args。
- 显式特化 `template<> int identity<int>(int)` 与偏特化 `template<class T> struct Box<T*>`
  是真正的特化，必须写入 is_specialization 及 specialization_args。
*/

/* 主模板 + 类外成员定义（不得被误判为特化） */
template <typename T>
struct Primary {
    void run(T v);
};

template <typename T>
void Primary<T>::run(T v) {
}

/* 函数模板 + 显式特化（必须被标记为特化，实参为 int） */
template <typename T>
T identity(T v) {
    return v;
}

template <>
int identity<int>(int v) {
    return v;
}

/* 类模板偏特化（必须被标记为特化，实参为 T*） */
template <typename T>
struct Partial {
    T value;
};

template <typename T>
struct Partial<T*> {
    T* ptr;
};
