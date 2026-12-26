package inferred;

public class PkgUser {
  public String getName() {
    return "x";
  }

  public void run() {
    new PkgUser().getName();
  }
}
