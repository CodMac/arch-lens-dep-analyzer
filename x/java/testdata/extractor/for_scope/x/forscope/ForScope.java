package x.forscope;

public class ForScope {

  static class Entry {
    int length() {
      return 1;
    }
  }

  int loop(Entry entry) {
    int total = 0;
    for (int length = 10; length > 0; length--)
    {
      total += length;
      break;
    }
    return total;
  }

  int condOnly(Entry entry, int n) {
    int total = 0;
    for (int length = n; length > 0; )
    {
      total += length;
      break;
    }
    return total;
  }

  int tryResource(Entry entry) throws Exception
  {
    int total = 0;
    try (java.io.StringReader length = new java.io.StringReader("x"))
    {
      total += length.read();
    }
    return total;
  }

  int patternVar(Entry entry)
  {
    if (entry instanceof Entry length && length.length() > 0)
    {
      return length.length();
    }
    return 0;
  }

  int multiDecl()
  {
    int total = 0;
    for (int a = 0, b = 10; a < b; a++)
    {
      total += a + b;
    }
    return total;
  }

  int sequential()
  {
    int total = 0;
    for (int idx = 0; idx < 3; idx++)
    {
      total += idx;
    }
    for (int idx = 0; idx < 3; idx++)
    {
      total += idx;
    }
    return total;
  }

  int nested()
  {
    int total = 0;
    for (int row = 0; row < 2; row++)
    {
      for (int row2 = 0; row2 < 2; row2++)
      {
        total += row + row2;
      }
    }
    return total;
  }
}
