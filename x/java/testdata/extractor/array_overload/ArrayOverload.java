package com.example.rel.arrayoverload;

public class ArrayOverload {

    public static class Box {}

    private final byte[] bytesField = new byte[0];
    private final Box[] boxesField = new Box[0];

    public static void take(byte value) {}
    public static void take(byte[] values) {}

    public static void takeObject(Object value) {}
    public static void takeObject(Object[] values) {}

    public static void takeBox(Box value) {}
    public static void takeBox(Box[] values) {}

    public static void takeMatrix(int[] values) {}
    public static void takeMatrix(int[][] values) {}

    public static byte[] bytes() { return new byte[0]; }
    public static Box[] boxes() { return new Box[0]; }

    public void run(byte b, byte[] bs, Box box, Box[] boxes, Object o, Object[] os, int[][] matrix) {
        take(b);              // take(byte)
        take(bs);             // take(byte[])
        take(new byte[0]);    // take(byte[])
        take((byte[]) o);     // take(byte[])
        take(bytesField);     // take(byte[])
        take(bytes());        // take(byte[])

        takeObject(o);            // takeObject(Object)
        takeObject(os);           // takeObject(Object[])
        takeObject(new Object[0]); // takeObject(Object[])

        takeBox(box);         // takeBox(Box)
        takeBox(boxes);       // takeBox(Box[])
        takeBox(new Box[0]);  // takeBox(Box[])
        takeBox(boxesField);  // takeBox(Box[])

        takeMatrix(matrix);   // takeMatrix(int[][])
    }
}
