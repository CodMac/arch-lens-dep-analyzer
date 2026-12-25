package x.sup;

public record Rec(int v) implements Mid {

  public int constUse() {
    return CONST;
  }

  public Nested nestedUse() {
    return null;
  }
}
