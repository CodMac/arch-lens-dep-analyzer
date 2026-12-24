package com.example.rel.overloadinherit;

public class OverloadInheritance {

  static class Param {}

  static class ChildParam extends Param {}

  static class Parent {

    String pick(String s) {
      return "string";
    }

    String pick(Param... ps) {
      return "varargs";
    }

  }

  static class Builder extends Parent {

    // 与调用 pick(p, c) 形参个数相同，但类型完全不兼容：不应抢走继承的变长重载。
    String pick(String a, String b) {
      return "two-string";
    }

    String run(Param p, ChildParam c) {
      return pick(p, c);
    }

    String runZero() {
      return pick();
    }

  }

  static class Control extends Parent {

    String pick(Param p, ChildParam c) {
      return "exact";
    }

    String run(Param p, ChildParam c) {
      return pick(p, c);
    }

  }

}
