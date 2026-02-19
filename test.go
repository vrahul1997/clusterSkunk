package main

import "fmt"

func twoSum(nums []int) []int {
	low, high := 0, len(nums)-1

	answer := []int{}

	for low < high {
		if nums[low] == nums[high] {
			if nums[low] == answer[low] {
			}
			answer = append(answer, nums[low])
		} else if nums[low] < nums[high] {
			high--
		} else {
			low++
		}
	}
	return []int{}
}

func main() {
	l := []int{1, 1, 2, 2, 3, 4, 4}
	answer := twoSum(l)
	fmt.Println(answer)
}
