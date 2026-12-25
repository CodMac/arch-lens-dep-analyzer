package x.sup;

// enum 的 implements 落在 java.interface.interfaces 键（class 才用 java.class.interfaces）。
public enum Leaf implements Mid {
  A;

  public int constUse() {
    return CONST;
  }

  public Nested nestedUse() {
    return null;
  }

  public void callBare() {
    // 枚举方法体内的裸调用：容器必须是枚举本身，再沿接口链找到默认方法。
    rootDefault();
  }
}
