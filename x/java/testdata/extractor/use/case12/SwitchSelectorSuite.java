package com.example.rel.use.case12;

/**
 * 覆盖 switch 分支标签的四种选择器类型：方法调用返回内部枚举、变量、字段、强转；
 * 以及常量变量（int/String）和外部枚举两类非内部枚举目标。
 */
public class SwitchSelectorSuite {

    static final int INT_CONST = 1;
    static final String STR_CONST = "s";

    private EventType field;

    private EventType byMethodCall() {
        return field;
    }

    String methodCallSelector(Event event) {
        switch (event.getType()) {
            case MESSAGE:
                return "m";
            case QUICK_REPLY:
                return "q";
            default:
                return "x";
        }
    }

    String variableSelector(EventType type) {
        switch (type) {
            case HELLO:
                return "h";
            case POSTBACK:
                return "p";
            default:
                return "x";
        }
    }

    String fieldSelector() {
        switch (field) {
            case HELLO:
                return "h";
            default:
                return "x";
        }
    }

    String castSelector(Object o) {
        switch ((EventType) o) {
            case POSTBACK:
                return "p";
            default:
                return "x";
        }
    }

    String arrowSelector(Event event) {
        return switch (event.getType()) {
            case HELLO, MESSAGE -> "hm";
            default -> "x";
        };
    }

    String intConstantSelector(int k) {
        switch (k) {
            case INT_CONST:
                return "i";
            default:
                return "x";
        }
    }

    String stringConstantSelector(String s) {
        switch (s) {
            case STR_CONST:
                return "s";
            default:
                return "x";
        }
    }

    String externalEnumSelector() {
        switch (Thread.currentThread().getState()) {
            case NEW:
                return "n";
            case RUNNABLE:
                return "r";
            default:
                return "x";
        }
    }
}
