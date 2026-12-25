package x.sup;

public interface Root {

  int CONST = 7;

  class Nested {
  }

  default void rootDefault() {
    // 接口默认方法内的裸调用：容器必须是接口本身。
    rootHelper();
  }

  default void rootHelper() {
  }
}
