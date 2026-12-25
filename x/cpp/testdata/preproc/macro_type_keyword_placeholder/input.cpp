// 类名占位函数宏：宏调用只承担「声明这个类」的语法角色，类名由实参提供。
// 保留实参标识符、置空宏名与括号后恢复为普通类声明。
#define TEST_CLASS(class_name) class_name; struct test_attr {}; class class_name : public base_class

struct base_class {};

class TEST_CLASS(assert_that_demo) {
public:
    void run() {}
};
