import React from "react";
import {useForm} from "react-hook-form";
import {useNavigate} from "react-router-dom";
import Button from "../components/Button";
import Panel from "../components/Panel";
import Input from "../components/Input";
import Label from "../components/Label";
import {Flash} from "../components/Flash";
import Error from "../components/Error";
import {useAuth} from "../context/AuthContext";

const Login = () => {
    const {register, handleSubmit, formState: {errors}} = useForm();
    const {login} = useAuth();
    const navigate = useNavigate();

    const onSubmit = async data => {
        try {
            await login(data);
            const remembered = window.sessionStorage.getItem("where-you-were");
            navigate(remembered && remembered !== "/login" ? remembered : "/control");
        } catch (error) {
            window.flash("Login failed. Username or Password wrong.", "red");
        }
    };

    return (
        <div className="min-h-screen flex items-center justify-center bg-black px-4">
            <Panel
                title="Login"
                content={
                    <form onSubmit={handleSubmit(onSubmit)}>
                        <div className="mb-4">
                            <Label text="Username" htmlFor="username"/>
                            <Input register={register("username", {required: true})} placeholder="Username"/>
                            <Error error={errors.username} message="Username is required"/>
                        </div>
                        <div className="mb-6">
                            <Label text="Password" htmlFor="password"/>
                            <Input register={register("password", {required: true})}
                                   type="password" placeholder="******************"/>
                            <Error error={errors.password} message="Password is required"/>
                        </div>
                        <div className="text-center">
                            <Button type="success" className="w-full" isSubmit={true}>Sign In</Button>
                        </div>
                    </form>
                }
            />
            <Flash/>
        </div>
    );
};

export default Login;
