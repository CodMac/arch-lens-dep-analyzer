/* 三元条件表达式接收者：两个分支同类型时按该类型解析成员调用。 */
namespace cr {

class Box {
public:
    int value() const;
    int* data();
};

void use_cond(Box* a, Box* b, bool pick) {
    (pick ? a : b)->value();
    (pick ? a : b)->data();
}

} // namespace cr
