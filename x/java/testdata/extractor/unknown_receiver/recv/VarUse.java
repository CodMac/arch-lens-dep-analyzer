package recv;

public class VarUse {
  public void run() {
    var v = new Item();
    v.getName();
    v.getChild().getName();
    v.name = "x";
  }

  public void ext(java.io.File f) {
    f.getName();
  }
}
