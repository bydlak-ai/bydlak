cmake_minimum_required(VERSION 3.20)
project(inventory CXX)

set(CMAKE_CXX_STANDARD 20)

add_library(geometry src/geometry.cpp)

add_executable(server
  src/main.cpp
  src/server.cpp
)
target_link_libraries(server PRIVATE geometry)

function(add_test_target name)
  add_executable(${name} tests/${name}.cpp)
  target_link_libraries(${name} PRIVATE geometry)
endfunction()
