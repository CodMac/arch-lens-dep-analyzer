#if defined(WIN32)
static void setBinaryMode(FILE *file, int isOutput){
  if( isOutput ) fflush(file);
}
#else
# define setBinaryMode(X,Y)
#endif
