package x.infer;

// 每个重载对都把更宽泛的类型声明在前；且每个场景独立成一个方法，
// 使得「是否命中精确重载」的断言不会被同文件其它调用交叉满足。
public class LiteralOverloadSuite {
    private String field = "";

    void charArg(int c) {}
    void charArg(char c) {}

    void longArg(int v) {}
    void longArg(long v) {}

    void floatArg(double v) {}
    void floatArg(float v) {}

    void stringArg(Object o) {}
    void stringArg(String s) {}

    void boolArg(Object o) {}
    void boolArg(boolean b) {}

    void thisArg(Object o) {}
    void thisArg(LiteralOverloadSuite s) {}

    void classArg(Object o) {}
    void classArg(Class<?> c) {}

    void fieldArg(Object o) {}
    void fieldArg(String s) {}

    void condArg(long l) {}
    void condArg(int i) {}

    void switchArg(Object o) {}
    void switchArg(int i) {}

    void binaryArg(Object o) {}
    void binaryArg(int i) {}

    void concatArg(Object o) {}
    void concatArg(String s) {}

    void pChar(char ch) { charArg('a'); }
    void pLongDec() { longArg(1L); }
    void pLongHex() { longArg(0x1FL); }
    void pLongBin() { longArg(0b101L); }
    void pLongOct() { longArg(010L); }
    void pFloatDec() { floatArg(1.0f); }
    void pFloatExp() { floatArg(1e3f); }
    void pTextBlock() { stringArg("""
            text"""); }
    void pConcat(int i) { stringArg("a" + i); }
    void pBinary(int i) { binaryArg(i + 1); }
    void pTernary(int i, boolean b) { condArg(b ? i : i); }
    void pRelational(int i) { boolArg(i > 0); }
    void pUnary(boolean b) { boolArg(!b); }
    void pInstanceof(int i) { boolArg(i instanceof Integer); }
    void pThis() { thisArg(this); }
    void pThisField() { fieldArg(this.field); }
    void pClassLiteral() { classArg(String.class); }
    void pSwitch(int i) { switchArg(switch (i) {
        case 1 -> 1;
        default -> 0;
    }); }
}
