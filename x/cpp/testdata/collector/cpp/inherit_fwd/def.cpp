/* 定义文件：基类 + 派生类覆盖方法。 */

struct FwdBase {
    virtual void run();
};

struct FwdDerived : public FwdBase {
    void run() override;
};
